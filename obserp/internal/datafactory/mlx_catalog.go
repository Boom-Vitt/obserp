package datafactory

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// MLXCatalogModel is an Apple Silicon native MLX checkpoint the Data Factory can trust and serve.
type MLXCatalogModel struct {
	Repo      string  `json:"repo"`
	Role      string  `json:"role"` // chat | embedding | rerank | ocr | asr
	EstSizeGB float64 `json:"est_size_gb"`
	MinRAMGB  float64 `json:"min_ram_gb"`
	Note      string  `json:"note"`
	// Vision chat checkpoints also serve the ocr role (receipt OCR, image chat) through mlx-vlm.
	Vision bool `json:"vision,omitempty"`
}

const DefaultMLXChat = "mlx-community/Qwen3.5-4B-MLX-4bit"

// DefaultMLXOCR reads receipts in its own resident worker (mlx_ocr.py); the chat model extracts the fields.
const DefaultMLXOCR = "iapp/OpenThai2.2-OCR-Markdown-20261127"

// DefaultMLXASR is the Thai dictation model; the entries after it in the asr role are its fallbacks.
const DefaultMLXASR = paxaMLXASR

const paxaMLXASR = "paxalabs/paxa-poopeyasr-50m-4bit-mlx"
const pathummaMLXASR = "nectec/Pathumma-stt-th-fastconformer-rnnt-large"

// Reserve the five primary roles before spending the tier budget on alternatives.
var AppleSiliconMLXCatalog = []MLXCatalogModel{
	{Repo: DefaultMLXChat, Role: "chat", EstSizeGB: 2.9, MinRAMGB: 8, Note: "Lightweight Thai/English ERP chat, tool calling & vision (Qwen3.5-4B 4-bit, 256K ctx, hybrid DeltaNet tiny KV cache)", Vision: true},
	{Repo: DefaultMLXOCR, Role: "ocr", EstSizeGB: 2.6, MinRAMGB: 16, Note: "Thai receipt and document OCR to Markdown (OpenThai2.2 OCR, nemotron_parse), needs mlx-vlm"},
	{Repo: "mlx-community/Qwen3-Embedding-4B-4bit-DWQ", Role: "embedding", EstSizeGB: 2.28, MinRAMGB: 8, Note: "Thai/English RAG vectors (last-token pooling)"},
	{Repo: "mlx-community/Qwen3-Reranker-0.6B-4bit", Role: "rerank", EstSizeGB: 0.35, MinRAMGB: 8, Note: "Thai/English RAG reranking (yes/no relevance)"},
	{Repo: paxaMLXASR, Role: "asr", EstSizeGB: 0.03, MinRAMGB: 8, Note: "Paxa PoopeyASR by Paxa Labs, 50.5M 4-bit MLX, CC BY-SA 4.0 weights / Apache-2.0 code, weights-only dir, Thai/English/Isan"},
	{Repo: "lmstudio-community/Qwen3.5-9B-MLX-4bit", Role: "chat", EstSizeGB: 5.54, MinRAMGB: 16, Note: "Fast Thai tool calling and image reading", Vision: true},
	{Repo: "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit", Role: "chat", EstSizeGB: 31.5, MinRAMGB: 48, Note: "Thai ERP chat and tool calling (OpenThai2.2, 3B active of 35B); text only"},
	// The Pathumma repo holds only a NeMo .nemo file: convert it
	// with scripts/local/pathumma_nemo_to_mlx.py, then trust the directory.
	{Repo: pathummaMLXASR, Role: "asr", EstSizeGB: 0.6, MinRAMGB: 8, Note: "Thai speech (NECTEC FastConformer-RNNT, CC-BY-4.0), converted to MLX, needs mlx-audio"},
	// Low-memory fallback. Trust a weights-only copy (model.safetensors, config.json, LICENSE, NOTICE, README.md;
	// never edge_mlx.py or frontend.npz). The licence is free for commercial use up to USD 10M group revenue a year;
	// a larger customer needs an iApp Enterprise License first.
	{Repo: "iapp/OpenThai2.1-ASR-Edge-20261205-MLX", Role: "asr", EstSizeGB: 0.13, MinRAMGB: 8, Note: "Thai speech (iApp OpenThai2.1 FastConformer TDT, rev fc233f9b, OpenThai Community License 1.1: commercial use needs group revenue <= USD 10M/yr or an Enterprise License), needs mlx-audio"},
	{Repo: "typhoon-ai/typhoon-whisper-turbo", Role: "asr", EstSizeGB: 1.5, MinRAMGB: 8, Note: "Mixed Thai/English speech (Whisper), needs mlx-audio"},
	{Repo: "mlx-community/Qwen3-ASR-1.7B-bf16", Role: "asr", EstSizeGB: 4.08, MinRAMGB: 8, Note: "Thai/English speech, needs mlx-audio"},
}

// MLXTierPlan admits models in priority order. From 48 GB, reserve 10 GB for the OS
// and apps and charge only the largest selectable model per role.
// OBSERP_AI_MEMORY_TIER=low picks that tier on a larger Mac too.
// PaddleOCR-VL-1.5 was dropped on 2026-12-05: it read English exactly but hallucinated Thai
// (character error rate above 400% on the audit fixtures) where the Qwen vision towers read it.
func MLXTierPlan(ramGB float64) []MLXCatalogModel {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OBSERP_AI_MEMORY_TIER")), "low") {
		ramGB = min(ramGB, 32)
	}
	budget, perRole := ramGB*0.75-4, ramGB >= 47.5
	if perRole {
		budget = ramGB - 10
	} else if ramGB >= 15.5 {
		// The five primary models need 8.16 GB on the 16 GB tier.
		budget = max(budget, 8.25)
	}
	var plan []MLXCatalogModel
	held := map[string]float64{}
	for _, m := range AppleSiliconMLXCatalog {
		cost := m.EstSizeGB
		if perRole {
			cost = max(0, cost-held[m.Role])
		}
		if m.MinRAMGB > ramGB+0.5 || cost > budget {
			continue
		}
		budget -= cost
		held[m.Role] = max(held[m.Role], m.EstSizeGB)
		plan = append(plan, m)
	}
	return plan
}

// LocalMLXModel is an MLX checkpoint already on disk in a standard cache.
type LocalMLXModel struct {
	Repo   string `json:"repo"`
	Dir    string `json:"dir"`
	Source string `json:"source"` // huggingface_hub | lmstudio
	// Snapshot dirs are symlinks into blobs/; LinkMLXSnapshot flattens them before TrustMLXModelDir.
	Snapshot bool `json:"snapshot"`
}

// huggingFaceHubDir follows huggingface_hub: HF_HUB_CACHE, then HF_HOME/hub, then ~/.cache/huggingface/hub.
func huggingFaceHubDir(home string) string {
	if dir := strings.TrimSpace(os.Getenv("HF_HUB_CACHE")); dir != "" {
		return dir
	}
	if dir := strings.TrimSpace(os.Getenv("HF_HOME")); dir != "" {
		return filepath.Join(dir, "hub")
	}
	return filepath.Join(home, ".cache", "huggingface", "hub")
}

func looksLikeMLXRepo(repo string) bool {
	lo := strings.ToLower(repo)
	return strings.HasPrefix(lo, "mlx-community/") || strings.Contains(lo, "mlx")
}

func hasTopLevelSafetensors(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !strings.HasSuffix(strings.ToLower(e.Name()), ".safetensors") {
			continue
		}
		// Stat follows hub symlinks; an incomplete download leaves a dangling or empty target.
		if info, err := os.Stat(filepath.Join(dir, e.Name())); err == nil && info.Mode().IsRegular() && info.Size() > 0 {
			return true
		}
	}
	return false
}

// DiscoverLocalMLXModels lists MLX checkpoints with weights in the Hugging Face hub cache
// (refs/main snapshot) and the LM Studio models folder of the current user.
func DiscoverLocalMLXModels() ([]LocalMLXModel, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	var out []LocalMLXModel
	hub := huggingFaceHubDir(home)
	entries, _ := os.ReadDir(hub)
	for _, e := range entries {
		name, ok := strings.CutPrefix(e.Name(), "models--")
		if !ok || !e.IsDir() {
			continue
		}
		org, model, ok := strings.Cut(name, "--")
		if !ok {
			continue
		}
		repo := org + "/" + model
		ref, err := os.ReadFile(filepath.Join(hub, e.Name(), "refs", "main"))
		rev := strings.TrimSpace(string(ref))
		if err != nil || rev == "" || strings.ContainsAny(rev, `/\.`) || !looksLikeMLXRepo(repo) {
			continue
		}
		dir := filepath.Join(hub, e.Name(), "snapshots", rev)
		if hasTopLevelSafetensors(dir) {
			out = append(out, LocalMLXModel{Repo: repo, Dir: dir, Source: "huggingface_hub", Snapshot: true})
		}
	}
	lms := filepath.Join(home, ".lmstudio", "models")
	orgs, _ := os.ReadDir(lms)
	for _, o := range orgs {
		models, _ := os.ReadDir(filepath.Join(lms, o.Name()))
		for _, m := range models {
			repo := o.Name() + "/" + m.Name()
			dir := filepath.Join(lms, o.Name(), m.Name())
			if m.IsDir() && looksLikeMLXRepo(repo) && hasTopLevelSafetensors(dir) {
				out = append(out, LocalMLXModel{Repo: repo, Dir: dir, Source: "lmstudio"})
			}
		}
	}
	return out, nil
}

// LinkMLXSnapshot flattens a hub snapshot into <store>/mlx-models/<org--name> with hardlinks to the
// cached blobs, so TrustMLXModelDir (which refuses symlinks) can accept it without copying weights.
// It never copies: a cross-volume cache fails instead of duplicating gigabytes.
func (s *Store) LinkMLXSnapshot(m LocalMLXModel) (string, error) {
	org, model, ok := strings.Cut(m.Repo, "/")
	if !ok || CleanName(org) != org || CleanName(model) != model || !filepath.IsAbs(m.Dir) {
		return "", fmt.Errorf("invalid MLX snapshot %q", m.Repo)
	}
	unlock, err := s.lockStore()
	if err != nil {
		return "", err
	}
	defer unlock()
	if _, err := s.ensurePrivateDir(); err != nil {
		return "", err
	}
	parent := filepath.Join(s.Root, "mlx-models")
	target := filepath.Join(parent, org+"--"+model)
	for _, dir := range []string{parent, target} {
		rel, _ := filepath.Rel(s.Root, dir)
		if err := phiguard.MkdirAll(s.Root, rel, 0o700); err != nil {
			return "", err
		}
		if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", fmt.Errorf("%s must be a direct directory", dir)
		}
	}
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		src, err := filepath.EvalSymlinks(filepath.Join(m.Dir, e.Name()))
		if err != nil {
			return "", err
		}
		srcInfo, err := os.Stat(src)
		if err != nil {
			return "", err
		}
		if !srcInfo.Mode().IsRegular() {
			continue // MLX checkpoints are flat; nested folders are not used by mlx_lm.
		}
		dest := filepath.Join(target, e.Name())
		if destInfo, err := os.Lstat(dest); err == nil {
			if os.SameFile(srcInfo, destInfo) {
				continue
			}
			return "", fmt.Errorf("%s already exists with different content", dest)
		}
		// The cache path is read relative to target, so only the folders below their common parent are screened.
		srcRel, err := filepath.Rel(target, src)
		if err != nil {
			return "", err
		}
		if err := phiguard.Link(target, srcRel, e.Name()); err != nil {
			return "", fmt.Errorf("hardlink %s (cache on another volume?): %w", e.Name(), err)
		}
	}
	return target, nil
}
