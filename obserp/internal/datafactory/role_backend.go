package datafactory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// LocalRoleBackend describes an installed model for one role. Paths stay on the host.
type LocalRoleBackend struct {
	Role      string `json:"role"`
	Backend   string `json:"backend"`
	Model     string `json:"model,omitempty"`
	Source    string `json:"source,omitempty"`
	Path      string `json:"-"`
	Projector string `json:"-"`
	Reason    string `json:"reason"`
	Error     string `json:"error,omitempty"`
}

// vision is the image chat model (on the chat server); ocr may be a receipt parser in its own worker.
var localRoles = []string{"chat", "embedding", "ocr", "vision", "asr", "rerank"}

func resolveRoleBackend(role string, mlx LocalRoleBackend, reason string, ggufs []LocalRoleBackend) LocalRoleBackend {
	if reason == "" {
		if mlx.Reason == "" {
			mlx.Reason = "mlx_model_loaded"
		}
		return mlx
	}
	for _, m := range ggufs {
		if m.Role == role {
			m.Reason = reason
			return m
		}
	}
	return LocalRoleBackend{Role: role, Backend: "unavailable", Reason: reason, Error: "No usable MLX model or compatible installed llama.cpp GGUF for " + role + "."}
}

// ResolveLocalRolePlan checks the tier's authorized local MLX checkpoints and the
// GGUF files a local llama-server can load. It never starts a server.
func (s *Store) ResolveLocalRolePlan(ctx context.Context, hw HardwareSummary) []LocalRoleBackend {
	return s.resolveLocalRolePlan(ctx, hw, true)
}

// InstalledRolePlan checks trusted checkpoints and runtime packages without evaluating weights.
func (s *Store) InstalledRolePlan(ctx context.Context, hw HardwareSummary) []LocalRoleBackend {
	return s.resolveLocalRolePlan(ctx, hw, false)
}

func (s *Store) resolveLocalRolePlan(ctx context.Context, hw HardwareSummary, verifyInference bool) []LocalRoleBackend {
	if ctx == nil {
		ctx = context.Background()
	}
	home, homeErr := os.UserHomeDir()
	policyErr := bundle.CheckLocalModels()
	if homeErr != nil || policyErr != nil {
		reason := "home_unavailable"
		if policyErr != nil {
			reason = "local_models_disabled"
		}
		var plan []LocalRoleBackend
		for _, role := range localRoles {
			plan = append(plan, LocalRoleBackend{Role: role, Backend: "unavailable", Reason: reason, Error: reason})
		}
		return plan
	}
	plan := MLXTierPlan(hw.RAMGB)
	var rt verifiedMLXRuntime
	var trusted []string
	if runtime.GOOS == "darwin" && runtime.GOARCH == "arm64" && hw.OS == "darwin" && hw.Arch == "arm64" {
		rt, _ = s.resolveTrustedMLXRuntime(ctx)
		trusted, _ = readPrivatePolicyLines(s, s.TrustedMLXModelsFile())
	}
	var out, ggufs []LocalRoleBackend
	scanned := false
	for _, role := range localRoles {
		mlx, reason := s.usableMLX(ctx, home, role, plan, rt, trusted, verifyInference)
		if ctx.Err() != nil {
			out = append(out, LocalRoleBackend{Role: role, Backend: "unavailable", Reason: "probe_cancelled", Error: ctx.Err().Error()})
			continue
		}
		if bundle.DirectMLXOnly() {
			if reason != "" {
				out = append(out, LocalRoleBackend{Role: role, Backend: "unavailable", Reason: reason, Error: "Authorize a compatible local MLX checkpoint and its runtime for " + role})
				continue
			}
			out = append(out, mlx)
			if role == "chat" && !verifyInference {
				for _, candidate := range plan {
					if candidate.Role != "chat" || candidate.Repo == mlx.Model {
						continue
					}
					if alt, why := s.usableMLX(ctx, home, role, []MLXCatalogModel{candidate}, rt, trusted, false); why == "" {
						out = append(out, alt)
					}
				}
			}
			continue
		}
		if reason != "" && !scanned {
			if llamaServerInstalled() {
				ggufs = cachedGGUFs(ctx, home)
			}
			scanned = true
		}
		out = append(out, resolveRoleBackend(role, mlx, reason, ggufs))
	}
	if bundle.DirectMLXOnly() && !verifyInference && rt.RealExecutable != "" {
		for _, dir := range trusted {
			if slices.ContainsFunc(out, func(m LocalRoleBackend) bool { return m.Path == dir }) {
				continue
			}
			// A catalog checkpoint omitted by the RAM tier keeps that tier restriction.
			if slices.ContainsFunc(AppleSiliconMLXCatalog, func(m MLXCatalogModel) bool {
				return filepath.Base(dir) == filepath.Base(m.Repo) || filepath.Base(dir) == strings.ReplaceAll(m.Repo, "/", "--")
			}) {
				continue
			}
			if _, err := s.validateTrustedMLXModelDir(dir); err != nil {
				continue
			}
			var cfg struct {
				ModelType     string   `json:"model_type"`
				Architectures []string `json:"architectures"`
			}
			raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
			if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.ModelType == "" || filepath.Base(cfg.ModelType) != cfg.ModelType {
				continue
			}
			if !slices.ContainsFunc(cfg.Architectures, func(a string) bool { return strings.HasSuffix(a, "ForCausalLM") }) {
				continue
			}
			if _, ok := mlxLMSupports(rt, dir); !ok {
				continue
			}
			id := filepath.Base(dir)
			if slices.ContainsFunc(out, func(m LocalRoleBackend) bool { return strings.EqualFold(m.Model, id) }) {
				continue
			}
			out = append(out, LocalRoleBackend{Role: "chat", Backend: "mlx", Model: id, Path: dir, Source: "mlx_lm", Reason: "mlx_checkpoint_installed"})
		}
	}
	return out
}

// DirectChatChoice resolves only trusted chat checkpoints. A tier downgrade is
// valid only for the built-in role default, never for an arbitrary model grant.
func DirectChatChoice(plan []LocalRoleBackend, requested string, fallback bool) (LocalRoleBackend, bool) {
	requested = strings.TrimSpace(requested)
	var first LocalRoleBackend
	for _, m := range plan {
		if m.Role != "chat" || m.Backend != "mlx" {
			continue
		}
		if first.Model == "" {
			first = m
		}
		if requested == "" || strings.EqualFold(m.Model, requested) || m.Path == requested {
			return m, true
		}
	}
	if fallback && requested == DefaultMLXChat && first.Model != "" {
		return first, true
	}
	return LocalRoleBackend{}, false
}

// hasVisionTower reports a multimodal checkpoint whose vision weights were kept.
func hasVisionTower(dir string) bool {
	var cfg struct {
		Vision       json.RawMessage `json:"vision_config"`
		LanguageOnly bool            `json:"language_model_only"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	return err == nil && json.Unmarshal(raw, &cfg) == nil && len(cfg.Vision) > 0 && string(cfg.Vision) != "null" && !cfg.LanguageOnly
}

// IsMLXOCRParser reports an image-to-Markdown OCR checkpoint (OpenThai2.2 OCR) served by
// mlx_ocr.py rather than the chat server. OBSERP_AI_OCR_PARSER=off hides it, so receipts go
// back to the chat model's vision tower.
func IsMLXOCRParser(dir string) bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OBSERP_AI_OCR_PARSER")), "off") {
		return false
	}
	var cfg struct {
		ModelType string `json:"model_type"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	return err == nil && json.Unmarshal(raw, &cfg) == nil && cfg.ModelType == "nemotron_parse"
}

// Use the same explicit binary override as the daemon for machines with a bundled server.
func llamaServerInstalled() bool {
	bin := os.Getenv("OBSERP_LLAMA_SERVER")
	if bin != "" {
		_, err := exec.LookPath(bin)
		return err == nil
	}
	if _, err := exec.LookPath("llama-server"); err == nil {
		return true
	}
	executable, err := os.Executable()
	if err != nil {
		return false
	}
	_, err = exec.LookPath(filepath.Join(bundle.DefaultRoot(executable), "llama", "llama-server"))
	return err == nil
}

func (s *Store) usableMLX(ctx context.Context, home, role string, tier []MLXCatalogModel, rt verifiedMLXRuntime, trusted []string, verifyInference bool) (LocalRoleBackend, string) {
	var empty LocalRoleBackend
	if rt.RealExecutable == "" {
		return empty, "mlx_runtime_unavailable"
	}
	// Prefer the dedicated parser for receipts, keeping vision chat as the fallback.
	if role == "ocr" {
		if i := slices.IndexFunc(tier, func(m MLXCatalogModel) bool { return m.Repo == DefaultMLXOCR }); i > 0 {
			tier = slices.Concat(tier[i:i+1], tier[:i], tier[i+1:])
		}
	}
	// A named ASR override still goes through the normal trust, runtime and load checks.
	if preferred := os.Getenv("OBSERP_ASR_MODEL"); role == "asr" && preferred != "" {
		for _, m := range AppleSiliconMLXCatalog {
			if m.Role == role && m.Repo == preferred {
				tier = append([]MLXCatalogModel{m}, slices.DeleteFunc(slices.Clone(tier), func(c MLXCatalogModel) bool { return c.Repo == preferred })...)
				break
			}
		}
	}
	reason := "mlx_weights_missing"
	skipped := "" // an earlier tier checkpoint the trusted mlx_lm cannot load
	fallback := func(b LocalRoleBackend) LocalRoleBackend {
		if skipped != "" {
			b.Reason = "fallback: " + skipped + "; authorize a newer runtime with data-factory trust-runtime"
			if _, seen := loggedMLXFallbacks.LoadOrStore(role+b.Reason, true); !seen {
				log.Printf("data factory: %s role uses %s; %s", role, b.Model, b.Reason)
			}
		}
		return b
	}
	for _, m := range tier {
		if m.Role != role && !((role == "ocr" || role == "vision") && m.Vision) {
			continue
		}
		candidates := []string{filepath.Join(s.Root, "mlx-models", strings.ReplaceAll(m.Repo, "/", "--")), filepath.Join(home, ".lmstudio", "models", filepath.FromSlash(m.Repo))}
		// Trust entries can point at an existing named checkpoint outside either cache.
		for _, dir := range trusted {
			if (filepath.Base(dir) == filepath.Base(m.Repo) || filepath.Base(dir) == strings.ReplaceAll(m.Repo, "/", "--")) && !slices.Contains(candidates, dir) {
				candidates = append(candidates, dir)
			}
		}
		for _, dir := range candidates {
			if !hasTopLevelSafetensors(dir) {
				continue
			}
			if !slices.Contains(trusted, dir) {
				reason = "mlx_model_untrusted"
				continue
			}
			if _, err := s.validateTrustedMLXModelDir(dir); err != nil {
				reason = "mlx_model_untrusted"
				continue
			}
			if (role == "ocr" || role == "vision") && !hasVisionTower(dir) && (role == "vision" || !IsMLXOCRParser(dir)) {
				reason = "mlx_vision_weights_missing"
				continue
			}
			module := "mlx_lm"
			switch role {
			case "ocr", "vision":
				module = "mlx_vlm"
			case "asr":
				module = "mlx_audio"
				if m.Repo == paxaMLXASR {
					module = "mlx.nn"
					if info, err := os.Stat(filepath.Join(dir, "model.safetensors")); err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
						continue
					}
				}
			}
			if module == "mlx_lm" {
				if mt, ok := mlxLMSupports(rt, dir); !ok {
					reason = "mlx_lm_lacks_" + mt
					if skipped == "" {
						skipped = m.Repo + " needs an mlx_lm runtime with " + mt
					}
					continue
				}
			}
			if !verifyInference {
				installed := func(name string) bool {
					info, err := os.Stat(filepath.Join(rt.SitePackages, strings.ReplaceAll(name, ".", "/"), "__init__.py"))
					return err == nil && info.Mode().IsRegular()
				}
				if module == "mlx.nn" && !installed("numpy") {
					reason = "numpy_not_installed"
					continue
				}
				if !installed(module) {
					reason = module + "_not_installed"
					continue
				}
				return fallback(LocalRoleBackend{Role: role, Backend: "mlx", Model: m.Repo, Path: dir, Source: module, Reason: "mlx_checkpoint_installed"}), ""
			}
			failure := probeMLXModel(ctx, rt, s.Root, home, module, role, dir)
			if failure == "" {
				return fallback(LocalRoleBackend{Role: role, Backend: "mlx", Model: m.Repo, Path: dir, Source: module}), ""
			}
			if reason == "mlx_weights_missing" {
				reason = failure
			}
		}
	}
	return empty, reason
}

var loggedMLXFallbacks sync.Map

// mlxLMSupports reports a checkpoint's model_type and whether the trusted mlx_lm ships it, as a
// models/<type>.py file or a MODEL_REMAPPING entry. OpenThai2.2 (qwen4_exp) needs mlx-lm newer than 0.32.2.
func mlxLMSupports(rt verifiedMLXRuntime, dir string) (string, bool) {
	var cfg struct {
		ModelType string `json:"model_type"`
	}
	raw, err := os.ReadFile(filepath.Join(dir, "config.json"))
	if err != nil || json.Unmarshal(raw, &cfg) != nil || cfg.ModelType == "" || filepath.Base(cfg.ModelType) != cfg.ModelType {
		return cfg.ModelType, true // the load probe reports configs it cannot read
	}
	pkg := filepath.Join(rt.SitePackages, "mlx_lm")
	// Newer mlx_lm ships each architecture as a package (models/<type>/__init__.py).
	for _, f := range []string{cfg.ModelType + ".py", filepath.Join(cfg.ModelType, "__init__.py")} {
		if info, err := os.Stat(filepath.Join(pkg, "models", f)); err == nil && info.Mode().IsRegular() {
			return cfg.ModelType, true
		}
	}
	utils, _ := os.ReadFile(filepath.Join(pkg, "utils.py"))
	return cfg.ModelType, bytes.Contains(utils, []byte(`"`+cfg.ModelType+`":`))
}

// Load local weights with the pinned interpreter and the same no-site/offline environment
// as CallMLXChat. A package on sys.path alone does not establish model compatibility.
const roleModelProbe = `import sys, importlib.util
sys.path.append(sys.argv[1])
module, role, path = sys.argv[2:]
if importlib.util.find_spec(module) is None:
    sys.exit(42)
import mlx.core as mx
if not mx.metal.is_available():
    sys.exit(43)
if module == "mlx_lm":
    from mlx_lm import load
    model, tokenizer = load(path, lazy=True, trust_remote_code=False)
    ids = mx.array([tokenizer.encode("1")])
    output = model.model(ids) if role == "embedding" else model(ids)
    mx.eval(output)
elif module == "mlx_vlm":
    from mlx_vlm import load
    model, processor = load(path, trust_remote_code=False)
elif module == "mlx_audio":
    from mlx_audio.stt import load
    model = load(path)
`

func probeMLXModel(ctx context.Context, rt verifiedMLXRuntime, root, home, module, role, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	args := []string{"-I", "-S", "-c", roleModelProbe, rt.SitePackages, module, role, dir}
	if module == "mlx.nn" {
		// Closed stdin exits the embedded Paxa worker immediately after its strict weight load.
		args = []string{"-I", "-S", "-c", mlxASRScript, rt.SitePackages, dir, strconv.Itoa(os.Getpid())}
	}
	cmd, err := phiguard.Command(ctx, root, rt.RealExecutable, args...)
	if err != nil {
		return module + "_unusable"
	}
	cmd.Dir = root
	cmd.Env = sanitizedMLXEnv(home)
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 42 {
			return module + "_not_installed"
		}
		return module + "_unusable"
	}
	return ""
}
