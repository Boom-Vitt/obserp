package main

import (
	"bufio"
	"cmp"
	"container/list"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Boom-Vitt/obserp/internal/agent"
	"github.com/Boom-Vitt/obserp/internal/bundle"
	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/erpwire"
	"github.com/Boom-Vitt/obserp/internal/modules/rpcutil"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

const (
	defaultHuggingFaceBaseURL = "https://huggingface.co"
	defaultMLXContextTokens   = 65536
)

// Default loopback origins probed when no AI env is set. Vars so tests can aim them at fixtures.
var (
	defaultLlamaOrigin = "http://127.0.0.1:8080"
	defaultMLXOrigin   = "http://127.0.0.1:8081"
	defaultVLLMOrigin  = "http://127.0.0.1:8000" // `vllm serve` default port
)

var (
	hfRepoRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,95}/[A-Za-z0-9][A-Za-z0-9._-]{0,95}$`)
	hfFileRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,160}\.gguf$`)
	localIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,120}$`)
	shaHexRe  = regexp.MustCompile(`^[a-fA-F0-9]{64}$`)
)

type localAIBackend struct {
	Provider string // "llamacpp" | "mlx" | "vllm"
	Protocol string // "openai", or the in-process mlxVisionProtocol / mlxEmbedProtocol
	Origin   string
	// ModelPath is the authorized checkpoint for in-process MLX embedding.
	ModelPath string
}

type managedAIRuntime struct {
	omlxKey            string
	Provider           string
	ModelID            string
	Origin             string
	cmd                *exec.Cmd
	done               chan struct{}
	automatic          bool
	missedHealthChecks int          // guarded by aiStartMu
	healthyAt          atomic.Int64 // unix ns of the last good /health answer
}

func (m *managedAIRuntime) isAlive() bool {
	if m == nil {
		return false
	}
	select {
	case <-m.done:
		return false
	default:
		return true
	}
}

type localRuntimesStatus struct {
	DirectMLXOnly     bool   `json:"direct_mlx_only,omitempty"`
	LlamaCPPInstalled bool   `json:"llamacpp_installed"`
	LlamaCPPBinary    string `json:"llamacpp_binary,omitempty"`
	MLXSupported      bool   `json:"mlx_supported"`
	MLXInstalled      bool   `json:"mlx_installed"`
	MLXBinary         string `json:"mlx_binary,omitempty"`
	ManagedActive     bool   `json:"managed_active"`
	ManagedProvider   string `json:"managed_provider,omitempty"`
	ManagedModelID    string `json:"managed_model_id,omitempty"`
	ManagedOrigin     string `json:"managed_origin,omitempty"`
}

type hfCatalogModel struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Provider    string   `json:"provider"` // "llamacpp" | "mlx"
	Role        string   `json:"role"`     // "chat" | "embedding"
	HFRepo      string   `json:"hf_repo"`
	HFFile      string   `json:"hf_file,omitempty"`
	Revision    string   `json:"revision,omitempty"` // commit sha the pull is pinned to; empty pulls main
	EstSizeGB   float64  `json:"est_size_gb"`
	MinRAMGB    int      `json:"min_ram_gb"`
	License     string   `json:"license"`
	Status      string   `json:"status,omitempty"`
	Platforms   []string `json:"platforms,omitempty"`
	Recommended bool     `json:"recommended,omitempty"`
}

func (m hfCatalogModel) rev() string { return cmp.Or(m.Revision, "main") }

type installedLocalModel struct {
	ID         string `json:"id"`
	Provider   string `json:"provider"` // "llamacpp" | "mlx"
	Role       string `json:"role"`
	HFRepo     string `json:"hf_repo,omitempty"`
	HFFile     string `json:"hf_file,omitempty"`
	Revision   string `json:"revision,omitempty"`
	Path       string `json:"path"`
	SizeBytes  int64  `json:"size_bytes"`
	SHA256     string `json:"sha256,omitempty"`
	VerifiedAt string `json:"verified_at,omitempty"`
}

type hfDownloadJob struct {
	mu              sync.RWMutex `json:"-"`
	ID              string       `json:"id"`
	Provider        string       `json:"provider"`
	Role            string       `json:"role"`
	HFRepo          string       `json:"hf_repo"`
	HFFile          string       `json:"hf_file,omitempty"`
	Status          string       `json:"status"` // "downloading" | "verifying" | "ready" | "failed"
	BytesDownloaded int64        `json:"bytes_downloaded"`
	TotalBytes      int64        `json:"total_bytes"`
	Error           string       `json:"error,omitempty"`
	UpdatedAt       string       `json:"updated_at"`
	cancel          context.CancelFunc
	done            chan struct{} // closed when the download goroutine has written its last file
}

// view is the job as the API shows it, read under the job's lock.
func (job *hfDownloadJob) view() map[string]any {
	job.mu.RLock()
	defer job.mu.RUnlock()
	return map[string]any{
		"id":               job.ID,
		"provider":         job.Provider,
		"role":             job.Role,
		"hf_repo":          job.HFRepo,
		"hf_file":          job.HFFile,
		"status":           job.Status,
		"bytes_downloaded": job.BytesDownloaded,
		"total_bytes":      job.TotalBytes,
		"error":            job.Error,
		"updated_at":       job.UpdatedAt,
	}
}

var curatedHFCatalog = []hfCatalogModel{
	{
		ID:          "gemma4-26b-a4b-gguf",
		Label:       "Gemma 4 26B-A4B MoE IT (GGUF UD-Q4_K_M · Fast Sparse Decode)",
		Provider:    "llamacpp",
		Role:        "chat",
		HFRepo:      "unsloth/gemma-4-26B-A4B-it-GGUF",
		HFFile:      "gemma-4-26B-A4B-it-UD-Q4_K_M.gguf",
		EstSizeGB:   16.0,
		MinRAMGB:    24,
		License:     "Apache-2.0",
		Recommended: true,
	},
	{
		ID:        "gemma4-12b-gguf",
		Label:     "Gemma 4 12B IT Multimodal (GGUF Q4_K_M · Balanced 16 GB+)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "unsloth/gemma-4-12b-it-GGUF",
		HFFile:    "gemma-4-12b-it-Q4_K_M.gguf",
		EstSizeGB: 7.6,
		MinRAMGB:  16,
		License:   "Apache-2.0",
	},
	{
		ID:        "gemma4-e4b-gguf",
		Label:     "Gemma 4 E4B QAT IT (GGUF Q4_0 · Lightweight 8 GB+)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "google/gemma-4-E4B-it-qat-q4_0-gguf",
		HFFile:    "gemma-4-E4B_q4_0-it.gguf",
		EstSizeGB: 3.2,
		MinRAMGB:  8,
		License:   "Apache-2.0",
	},
	{
		ID:        "lfm3-1.7b-gguf",
		Label:     "Liquid LFM3 1.7B (GGUF Q4_K_M · Ultra-Lite 8 GB)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "LiquidAI/LFM3-1.7B-GGUF",
		HFFile:    "LFM3-1.7B-Q4_K_M.gguf",
		EstSizeGB: 1.02,
		MinRAMGB:  8,
		License:   "LFM Open License v1.0",
		Status:    "provisional",
	},
	{
		ID:        "aion-1.0-2.3b-gguf",
		Label:     "Aion 1.0 Instruct 2.3B (GGUF Q4_K_M · microsoft/Aion-1.0-Instruct-2.3B · 8 GB)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "Xylolabs/Aion-1.0-Instruct-2.3B-GGUF",
		HFFile:    "Aion-1.0-Instruct-2.3B-Q4_K_M.gguf",
		EstSizeGB: 1.5,
		MinRAMGB:  8,
		License:   "MIT",
		Status:    "provisional",
	},
	{
		ID:        "mimo-v2.6-9b-gguf",
		Label:     "MiMo V2.6 Distill Qwen 9B (GGUF Q4_K_M · XiaomiMiMo/MiMo-V2.6-Distill-Qwen-9B · 16 GB)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "bartowski/MiMo-V2.6-Distill-Qwen-9B-GGUF",
		HFFile:    "MiMo-V2.6-Distill-Qwen-9B-Q4_K_M.gguf",
		EstSizeGB: 5.8,
		MinRAMGB:  16,
		License:   "MIT",
		Status:    "provisional",
	},
	{
		ID:        "ternary-bonsai-2.5-27b-q2-gguf",
		Label:     "Ternary Bonsai 2.5 27B (GGUF Q2_0 · Opt-in 16 GB)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "prism-ml/Ternary-Bonsai-2.5-27B-GGUF",
		HFFile:    "Ternary-Bonsai-2.5-27B-Q2_0.gguf",
		EstSizeGB: 7.15,
		MinRAMGB:  16,
		License:   "Apache-2.0",
		Status:    "provisional",
	},
	{
		ID:        "sensenova-loop-9b-gguf",
		Label:     "SenseNova Loop 9B (GGUF Q4_K_M · 16 GB)",
		Provider:  "llamacpp",
		Role:      "chat",
		HFRepo:    "sensenova/SenseNova-Loop-9B-GGUF",
		HFFile:    "SenseNova-Loop-9B-Q4_K_M.gguf",
		EstSizeGB: 6.0,
		MinRAMGB:  16,
		License:   "Apache-2.0",
		Status:    "provisional",
	},
	{
		ID:          "nomic-embed-gguf",
		Label:       "Nomic Embed Text v1.5 (GGUF Q8_0 · RAG Vector Search)",
		Provider:    "llamacpp",
		Role:        "embedding",
		HFRepo:      "nomic-ai/nomic-embed-text-v1.5-GGUF",
		HFFile:      "nomic-embed-text-v1.5.Q8_0.gguf",
		EstSizeGB:   0.15,
		MinRAMGB:    1,
		License:     "Apache-2.0",
		Recommended: true,
	},
	{
		ID:          "qwen3.5-4b-mlx",
		Label:       "Qwen 3.5 4B Vision 4-bit (Apple Silicon Native MLX)",
		Provider:    "mlx",
		Role:        "chat",
		HFRepo:      datafactory.DefaultMLXChat,
		Revision:    "32f3e8ecf65426fc3306969496342d504bfa13f3",
		EstSizeGB:   2.9,
		MinRAMGB:    8,
		License:     "Apache-2.0",
		Platforms:   []string{"darwin/arm64"},
		Recommended: true,
	},
	{
		ID:        "qwen3.5-9b-mlx",
		Label:     "Qwen 3.5 9B Vision 4-bit (Apple Silicon Native MLX)",
		Provider:  "mlx",
		Role:      "chat",
		HFRepo:    "lmstudio-community/Qwen3.5-9B-MLX-4bit",
		EstSizeGB: 5.54,
		MinRAMGB:  16,
		License:   "Apache-2.0",
		Platforms: []string{"darwin/arm64"},
	},
	{
		ID:        "openthai2.2-qwen4-35b-a3b-mlx",
		Label:     "OpenThai 2.2 Qwen4 35B-A3B 4-bit (Apple Silicon Native MLX)",
		Provider:  "mlx",
		Role:      "chat",
		HFRepo:    "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit",
		Revision:  "dc0ec997a4aa9982249680c571c9562e17f24eea",
		EstSizeGB: 31.5,
		MinRAMGB:  48,
		License:   "Apache-2.0",
		Platforms: []string{"darwin/arm64"},
	},
	{
		ID:        "gemma4-26b-a4b-mlx",
		Label:     "Gemma 4 26B-A4B QAT 4-bit (Apple Silicon Native MLX)",
		Provider:  "mlx",
		Role:      "chat",
		HFRepo:    "lmstudio-community/gemma-4-26B-A4B-it-QAT-MLX-4bit",
		EstSizeGB: 14.8,
		MinRAMGB:  24,
		License:   "Apache-2.0",
		Platforms: []string{"darwin/arm64"},
	},
	{
		ID:        "gemma4-12b-mlx",
		Label:     "Gemma 4 12B IT 4-bit (Apple Silicon Native MLX)",
		Provider:  "mlx",
		Role:      "chat",
		HFRepo:    "lmstudio-community/gemma-4-12B-it-MLX-4bit",
		EstSizeGB: 7.1,
		MinRAMGB:  16,
		License:   "Apache-2.0",
		Platforms: []string{"darwin/arm64"},
	},
}

func validateLoopbackAIOrigin(raw, fallback string) (string, error) {
	val := strings.TrimSpace(raw)
	if val == "" {
		val = fallback
	}
	if !strings.Contains(val, "://") {
		val = "http://" + val
	}
	u, err := url.Parse(val)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", errors.New("ai: invalid loopback AI origin")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if !isLoopbackListenHost(host) {
		return "", errors.New("ai: non-loopback AI host refused")
	}
	if host == "localhost" {
		if port := u.Port(); port != "" {
			u.Host = net.JoinHostPort("127.0.0.1", port)
		} else {
			u.Host = "127.0.0.1"
		}
	}
	u.Path = ""
	return strings.TrimRight(u.String(), "/"), nil
}

// bundledRuntimeCandidates lists where a packaged build keeps name. obserpd runs from the
// bundle root itself (obserp.app/Contents/Resources/bundle), with llama-server in llama/.
func bundledRuntimeCandidates(name string) []string {
	var roots []string
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		roots = append(roots, dir, filepath.Join(dir, "bundle"))
	}
	if root := strings.TrimSpace(os.Getenv("OBSERP_BUNDLE")); filepath.IsAbs(root) {
		roots = append(roots, root)
	}
	var out []string
	for _, root := range roots {
		for _, sub := range []string{"llama", "mlx"} {
			out = append(out, filepath.Join(root, sub, name))
		}
	}
	return out
}

// firstRuntimeBinary returns the first candidate that exists. A bare name is a PATH lookup.
func firstRuntimeBinary(candidates ...string) string {
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if !filepath.IsAbs(c) {
			if p, err := exec.LookPath(c); err == nil {
				return p
			}
			continue
		}
		// F24: a file that cannot run would pass preflight, then fail after the working runtime stopped.
		// LookPath asks the kernel whether obserpd's user may execute it; any x bit is not enough (0641).
		if runtime.GOOS != "windows" {
			if _, err := exec.LookPath(c); err == nil {
				return c
			}
		} else if info, err := os.Stat(c); err == nil && !info.IsDir() {
			return c
		}
	}
	return ""
}

// findRuntimeBinary prefers the explicit override, then the bundled copy this build was
// tested with, then the host. A Finder launch has PATH=/usr/bin:/bin:/usr/sbin:/sbin, so
// PATH alone never finds a bundled or Homebrew runtime.
func findRuntimeBinary(envVar, name string, hostPaths ...string) string {
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	candidates := append([]string{strings.TrimSpace(os.Getenv(envVar))}, bundledRuntimeCandidates(name)...)
	return firstRuntimeBinary(append(candidates, hostPaths...)...)
}

func findLlamaServerBinary() string {
	return findRuntimeBinary("OBSERP_LLAMA_SERVER", "llama-server",
		"llama-server", "/opt/homebrew/bin/llama-server", "/usr/local/bin/llama-server")
}

func (rt *daemonRuntime) findMLXServerBinary() string {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		return ""
	}
	home, _ := os.UserHomeDir()
	inHome := func(parts ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, parts...)...)
	}
	var storeBinary string
	if rt.dataFactory != nil {
		root, err := rt.dataFactory.CheckedRoot()
		if err != nil {
			// Preserve explicit executable priority on a changed store while
			// refusing discovery through that store or another default.
			return firstRuntimeBinary(strings.TrimSpace(os.Getenv("OBSERP_MLX_SERVER")))
		}
		storeBinary = filepath.Join(root, "mlx-venv", "bin", "mlx_lm.server")
	}
	return findRuntimeBinary("OBSERP_MLX_SERVER", "mlx_lm.server",
		storeBinary,
		"mlx_lm.server", "/opt/homebrew/bin/mlx_lm.server", "/usr/local/bin/mlx_lm.server",
		inHome(".local", "bin", "mlx_lm.server"))
}

func (rt *daemonRuntime) detectLocalRuntimes(ctx context.Context) localRuntimesStatus {
	_ = ctx
	if bundle.DirectMLXOnly() {
		s := localRuntimesStatus{MLXSupported: true, DirectMLXOnly: bundle.DirectMLXChatFor(rt.env.AIProvider)}
		if bundle.CheckLocalModels() != nil {
			return s
		}
		plan, _ := rt.localRolePlan(ctx, true)
		for _, m := range plan {
			if m.Backend == "mlx" {
				s.MLXInstalled = true
			}
		}
		if m := rt.activeManagedRuntime(); m != nil {
			s.ManagedActive, s.ManagedProvider, s.ManagedModelID, s.ManagedOrigin = true, m.Provider, m.ModelID, m.Origin
		}
		return s
	}
	llamaBin := findLlamaServerBinary()
	mlxBin := rt.findMLXServerBinary()
	out := localRuntimesStatus{
		LlamaCPPInstalled: llamaBin != "",
		LlamaCPPBinary:    llamaBin,
		MLXSupported:      runtime.GOOS == "darwin" && runtime.GOARCH == "arm64",
		MLXInstalled:      mlxBin != "",
		MLXBinary:         mlxBin,
	}
	rt.aiMu.Lock()
	if rt.aiManaged != nil && rt.aiManaged.isAlive() {
		out.ManagedActive = true
		out.ManagedProvider = rt.aiManaged.Provider
		out.ManagedModelID = rt.aiManaged.ModelID
		out.ManagedOrigin = rt.aiManaged.Origin
	}
	rt.aiMu.Unlock()
	return out
}

// Pool idle sockets by origin only. Each send keeps its own client deadline,
// redirect policy and screened body. Active streams are limited by the seat queue.
var inferenceTransport = &http.Transport{
	MaxIdleConns:          16,
	MaxIdleConnsPerHost:   5,
	IdleConnTimeout:       30 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second,
}

func pooledInferenceClient(client *http.Client) *http.Client {
	// Keep the mobile refusal transport intact.
	if _, ok := client.Transport.(*http.Transport); ok {
		client.Transport = inferenceTransport
	}
	return client
}

func probeLoopbackEndpointOK(ctx context.Context, targetURL string) bool {
	pCtx, cancel := context.WithTimeout(ctx, 350*time.Millisecond)
	defer cancel()
	req, err := phiguard.NewRequest(pCtx, http.MethodGet, targetURL, nil) // the URL is screened like any send (D3i)
	if err != nil {
		return false
	}
	res, err := pooledInferenceClient(newLoopbackHTTPClient(400 * time.Millisecond)).Do(req)
	if err != nil {
		return false
	}
	// Read small health replies through EOF so the next request can reuse the socket.
	if res.ContentLength > 0 && res.ContentLength <= 4096 {
		_, _ = io.Copy(io.Discard, res.Body)
	}
	_ = res.Body.Close()
	return res.StatusCode == http.StatusOK
}

func (rt *daemonRuntime) activeManagedRuntime() *managedAIRuntime {
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	if rt.aiManaged != nil && rt.aiManaged.isAlive() {
		return rt.aiManaged
	}
	return nil
}

func (rt *daemonRuntime) resolveLocalAIBackend(ctx context.Context) (localAIBackend, error) {
	if bundle.DirectMLXChatFor(rt.env.AIProvider) {
		b := localAIBackend{Provider: "mlx", Protocol: "openai"}
		if m := rt.activeManagedRuntime(); m != nil && m.automatic {
			b.Origin = m.Origin
		}
		return b, nil
	}
	if rt.env.AIProvider == "omlx" {
		return localAIBackend{}, bundle.ErrDirectMLXOnly
	}
	rawAI := strings.TrimSpace(rt.env.AIBaseURL)
	if rawAI != "" {
		if _, err := validateLoopbackAIOrigin(rawAI, defaultLlamaOrigin); err != nil {
			return localAIBackend{}, err
		}
	}
	rawMLX := strings.TrimSpace(rt.env.MLXHost)
	if rawMLX != "" {
		if _, err := validateLoopbackAIOrigin(rawMLX, defaultMLXOrigin); err != nil {
			return localAIBackend{}, err
		}
	}

	if m := rt.activeManagedRuntime(); m != nil {
		return localAIBackend{Provider: m.Provider, Protocol: "openai", Origin: m.Origin}, nil
	}

	providerEnv := strings.ToLower(strings.TrimSpace(rt.env.AIProvider))
	switch providerEnv {
	case "llamacpp", "llama.cpp", "llama-server":
		origin, err := validateLoopbackAIOrigin(rawAI, defaultLlamaOrigin)
		if err != nil {
			return localAIBackend{}, err
		}
		return localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: origin}, nil
	case "mlx":
		fallback := defaultMLXOrigin
		if rawMLX == "" && rawAI != "" {
			rawMLX = rawAI
		}
		origin, err := validateLoopbackAIOrigin(rawMLX, fallback)
		if err != nil {
			return localAIBackend{}, err
		}
		return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: origin}, nil
	case "vllm":
		origin, err := validateLoopbackAIOrigin(rawAI, defaultVLLMOrigin)
		if err != nil {
			return localAIBackend{}, err
		}
		return localAIBackend{Provider: "vllm", Protocol: "openai", Origin: origin}, nil
	}

	if rawAI != "" {
		origin, _ := validateLoopbackAIOrigin(rawAI, defaultLlamaOrigin)
		return localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: origin}, nil
	}
	if rawMLX != "" {
		origin, _ := validateLoopbackAIOrigin(rawMLX, defaultMLXOrigin)
		return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: origin}, nil
	}
	if probeLoopbackEndpointOK(ctx, defaultLlamaOrigin+"/v1/models") {
		return localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: defaultLlamaOrigin}, nil
	}
	if probeLoopbackEndpointOK(ctx, defaultMLXOrigin+"/v1/models") {
		return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: defaultMLXOrigin}, nil
	}
	if rt.findMLXServerBinary() != "" && findLlamaServerBinary() == "" {
		return localAIBackend{Provider: "mlx", Protocol: "openai", Origin: defaultMLXOrigin}, nil
	}
	return localAIBackend{Provider: "llamacpp", Protocol: "openai", Origin: defaultLlamaOrigin}, nil
}

func inferModelCapabilities(name string) []string {
	lower := strings.ToLower(strings.TrimSpace(name))
	switch kind := localModelKind(name); kind {
	case "ocr":
		return []string{"ocr", "vision"}
	case "":
	default:
		return []string{kind}
	}
	caps := []string{"completion"}
	for _, token := range []string{"qwen3", "gemma4", "gemma-4", "inkling-2", "nemotron-3.5", "mimo-v2", "deepseek-r1", "qwq", "gpt-oss"} {
		if strings.Contains(lower, token) {
			caps = append(caps, "thinking")
			break
		}
	}
	if isVisionModel(localModelInfo{Name: name}) {
		caps = append(caps, "vision")
	}
	return caps
}

// localModelKind is "speech", "ocr" or "embedding" for a model that cannot chat, else "".
// OpenAI-style servers (mlx_lm.server) list bare ids, so the weights' config.json
// in the local Hugging Face cache is checked as well as the name.
func localModelKind(id string) string {
	modelType, archs := localHFModelConfig(id)
	meta := strings.ToLower(modelType + " " + strings.Join(archs, " "))
	name := strings.ToLower(id)
	hasAny := func(s string, subs ...string) bool {
		for _, sub := range subs {
			if strings.Contains(s, sub) {
				return true
			}
		}
		return false
	}
	switch {
	case hasAny(meta, "whisper", "asr", "speech", "wav2vec", "hubert", "forctc") ||
		hasAny(name, "whisper", "asr", "speech", "wav2vec", "w2v-bert", "forcedaligner", "-tts"):
		return "speech"
	case strings.Contains(meta, "ocr") || strings.Contains(name, "ocr"):
		return "ocr"
	// An architecture without a generation head ("XLMRobertaModel") only encodes.
	case hasAny(meta, "embedding") || (len(archs) > 0 && !strings.Contains(strings.ToLower(archs[0]), "for")) ||
		hasAny(name, "embed", "bge-", "nomic", "mxbai", "snowflake"):
		return "embedding"
	}
	return ""
}

// localHFModelConfig reads model_type and architectures for a repo id (or an
// absolute model directory) from the local Hugging Face cache; empty when absent.
func localHFModelConfig(id string) (string, []string) {
	path := ""
	if filepath.IsAbs(id) {
		path = filepath.Join(filepath.Clean(id), "config.json")
	} else {
		org, name, ok := strings.Cut(id, "/")
		if !ok || org == "" || name == "" || strings.Contains(name, "/") || strings.Contains(id, "..") || strings.ContainsAny(id, `*?[\:`) {
			return "", nil
		}
		cache := os.Getenv("HF_HUB_CACHE")
		if cache == "" {
			home := os.Getenv("HF_HOME")
			if home == "" {
				userHome, err := os.UserHomeDir()
				if err != nil {
					return "", nil
				}
				home = filepath.Join(userHome, ".cache", "huggingface")
			}
			cache = filepath.Join(home, "hub")
		}
		matches, _ := filepath.Glob(filepath.Join(cache, "models--"+org+"--"+name, "snapshots", "*", "config.json"))
		if len(matches) == 0 {
			return "", nil
		}
		path = matches[0]
	}
	f, err := os.Open(path)
	if err != nil {
		return "", nil
	}
	defer f.Close()
	var cfg struct {
		ModelType     string   `json:"model_type"`
		Architectures []string `json:"architectures"`
	}
	_ = json.NewDecoder(io.LimitReader(f, 1<<20)).Decode(&cfg)
	return cfg.ModelType, cfg.Architectures
}

func fetchOpenAIModelsWithClient(ctx context.Context, origin string, reqTimeout time.Duration, client *http.Client) ([]localModelInfo, error) {
	reqCtx, cancel := context.WithTimeout(ctx, reqTimeout)
	defer cancel()
	req, err := phiguard.NewRequest(reqCtx, http.MethodGet, origin+"/v1/models", nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("openai /v1/models HTTP %d", res.StatusCode)
	}
	var parsed struct {
		Data []struct {
			ID     string `json:"id"`
			Meta   any    `json:"meta,omitempty"`
			Remote any    `json:"remote,omitempty"`
		} `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&parsed); err != nil {
		return nil, err
	}
	out := make([]localModelInfo, 0, len(parsed.Data))
	for _, m := range parsed.Data {
		name := strings.TrimSpace(m.ID)
		if name == "" || m.Remote != nil || strings.Contains(strings.ToLower(name), "cloud") {
			continue
		}
		out = append(out, localModelInfo{
			Name:         name,
			Capabilities: inferModelCapabilities(name),
		})
	}
	return out, nil
}

func (rt *daemonRuntime) fetchBackendModels(ctx context.Context, backend localAIBackend) ([]localModelInfo, error) {
	if bundle.DirectMLXOnly() {
		if err := bundle.CheckLocalModels(); err != nil {
			return nil, err
		}
	}
	if bundle.DirectMLXChatFor(rt.env.AIProvider) {
		if backend.Provider != "mlx" {
			return nil, bundle.ErrDirectMLXOnly
		}
		plan, _ := rt.localRolePlan(ctx, true)
		var models []localModelInfo
		for _, m := range plan {
			if m.Backend != "mlx" {
				continue
			}
			caps := []string{"completion", "tools"}
			if m.Role == "embedding" {
				caps = []string{"embedding"}
			} else if m.Role != "chat" {
				continue
			}
			models = append(models, localModelInfo{Name: m.Model, Capabilities: caps})
		}
		return models, nil
	}
	if backend.Protocol == "openai" {
		if backend.Provider == "vllm" && !probeLoopbackEndpointOK(ctx, backend.Origin+"/health") {
			return nil, errors.New("vLLM server unhealthy at " + backend.Origin)
		}
		if m := rt.activeManagedRuntime(); m != nil && m.automatic && m.Origin == backend.Origin {
			if !probeLoopbackEndpointOK(ctx, m.Origin+"/health") {
				return nil, errors.New("managed MLX server unavailable")
			}
			return []localModelInfo{{Name: m.ModelID, Capabilities: inferModelCapabilities(m.ModelID)}}, nil
		}
		reqTimeout := 2500 * time.Millisecond
		clientTimeout := 3 * time.Second
		if rt != nil && rt.mobileMode && isTailscaleAIOrigin(backend.Origin) {
			reqTimeout = 5500 * time.Millisecond
			clientTimeout = 6 * time.Second
		}
		return fetchOpenAIModelsWithClient(ctx, backend.Origin, reqTimeout, pooledInferenceClient(rt.newAIHTTPClient(backend.Origin, clientTimeout)))
	}
	return nil, fmt.Errorf("ai: no model inventory for protocol %q", backend.Protocol)
}

func detectImageDataURLPrefix(b64 string) string {
	lower := strings.ToLower(strings.TrimSpace(b64))
	if strings.HasPrefix(lower, "data:") {
		return b64
	}
	mime := "image/png"
	if strings.HasPrefix(b64, "/9j/") {
		mime = "image/jpeg"
	} else if strings.HasPrefix(b64, "UklGR") {
		mime = "image/webp"
	}
	return "data:" + mime + ";base64," + b64
}

func buildOpenAIMessages(msgs []map[string]any, extraImageB64 string) []map[string]any {
	out := make([]map[string]any, 0, len(msgs))
	for i, m := range msgs {
		role, _ := m["role"].(string)
		content, _ := m["content"].(string)
		if role == "tool" {
			toolCallID, _ := m["tool_call_id"].(string)
			out = append(out, map[string]any{
				"role":         "tool",
				"tool_call_id": toolCallID,
				"content":      content,
			})
			continue
		}
		if tc := m["tool_calls"]; tc != nil {
			out = append(out, map[string]any{
				"role":       role,
				"content":    content,
				"tool_calls": tc,
			})
			continue
		}
		var imgs []string
		switch raw := m["images"].(type) {
		case []string:
			imgs = raw
		case []any:
			for _, item := range raw {
				if s, ok := item.(string); ok && s != "" {
					imgs = append(imgs, s)
				}
			}
		}
		if i == len(msgs)-1 && extraImageB64 != "" {
			imgs = append(imgs, extraImageB64)
		}
		if len(imgs) > 0 {
			parts := []map[string]any{
				{"type": "text", "text": content},
			}
			for _, img := range imgs {
				parts = append(parts, map[string]any{
					"type":      "image_url",
					"image_url": map[string]string{"url": detectImageDataURLPrefix(img)},
				})
			}
			out = append(out, map[string]any{"role": role, "content": parts})
		} else {
			out = append(out, map[string]any{"role": role, "content": content})
		}
	}
	return out
}

func estimateOpenAIRuneTokens(msgs []map[string]any) int {
	totalRunes := 0
	for _, m := range msgs {
		if s, ok := m["content"].(string); ok {
			totalRunes += len([]rune(s))
		}
	}
	return (totalRunes+2)/3 + 512
}

func (e daemonEnv) maxMLXContextTokens() int {
	if raw := strings.TrimSpace(e.MLXCtxSize); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 2048 && n <= 131072 {
			return n
		}
	}
	return defaultMLXContextTokens
}

func (rt *daemonRuntime) streamOpenAIChat(
	ctx context.Context,
	backend localAIBackend,
	model string,
	msgs []map[string]any,
	cleanB64 string,
	slot int,
	route agent.RouteDecision,
	tools []map[string]any,
	execTools func([]agentToolCall) []map[string]any,
	writeEvent func(map[string]any),
) (string, bool) {
	if backend.Provider == "mlx" {
		est := estimateOpenAIRuneTokens(msgs)
		maxCtx := rt.env.maxMLXContextTokens()
		if est > maxCtx {
			writeEvent(map[string]any{
				"type":    "error",
				"code":    "context_limit_exceeded",
				"message": fmt.Sprintf("Prompt exceeds safe MLX context window (%d > %d tokens); aborted before silent truncation.", est, maxCtx),
			})
			return "", true
		}
	}

	currentMsgs := append([]map[string]any(nil), msgs...)
	var allContent strings.Builder
	activeTools := tools
	// A round that already told the client why it failed must not be silently retried.
	// MLX's empty_model_response ends the loop cleanly so handleAIChat can write a plain Thai fallback.
	reportedError := false
	emptyModel := false
	emit := writeEvent
	writeEvent = func(ev map[string]any) {
		if ev["type"] == "error" && ev["code"] == "empty_model_response" {
			emptyModel = true
			return
		}
		reportedError = reportedError || ev["type"] == "error"
		emit(ev)
	}

	budget := rt.env.promptBudgetTokens(model)
	trim, _ := ctx.Value(aiTrimKey{}).(aiTrim)
	for round := 0; round < maxAgentToolRounds; round++ {
		roundImage := ""
		if round == 0 {
			roundImage = cleanB64
		}
		roundTools := activeTools
		if round+1 >= maxAgentToolRounds {
			// The final round cannot run another tool batch; withhold tools so the model answers in prose.
			roundTools = nil
		}
		// Tool results grow the prompt every round; refit before each request.
		fit := fitPromptBudget(currentMsgs, roundTools, budget, rt.env.promptLayoutCache())
		if !fit.OK {
			writeEvent(map[string]any{"type": "error", "code": "context_limit_exceeded", "message": promptTooLongTH})
			return "", true
		}
		applyFit := func(fit budgetFit) {
			currentMsgs = fit.Msgs
			trim.History += fit.History
			trim.Passages += fit.Passages
			if refit, ok := ctx.Value(ragRefitKey{}).(func(int)); ok && fit.Passages > 0 {
				refit(fit.Passages)
			}
		}
		applyFit(fit)
		roundCtx := withAITrim(ctx, trim)
		emptyModel = false
		roundText, roundCalls, errored := rt.streamOpenAIChatRound(roundCtx, backend, model, currentMsgs, roundImage, slot, route, roundTools, writeEvent)
		if errored && !emptyModel && len(roundTools) > 0 && round == 0 && !reportedError {
			// Retry cleanly without tools if local server rejects OpenAI tool schema.
			// execTools still holds the turn's offered list; a call the model writes now was never offered, so none runs.
			activeTools, execTools = nil, nil
			roundText, roundCalls, errored = rt.streamOpenAIChatRound(roundCtx, backend, model, currentMsgs, roundImage, slot, route, nil, writeEvent)
		}
		if ctx.Err() == nil && roundTools == nil && len(activeTools) > 0 && roundText == "" && (!errored || emptyModel) && !reportedError {
			// After a long tool chain the tool-less last round often comes back empty (gate 12-11: 13 of 27); with tools it answered.
			if fit := fitPromptBudget(currentMsgs, activeTools, budget, rt.env.promptLayoutCache()); fit.OK {
				applyFit(fit)
				emptyModel = false
				roundText, roundCalls, errored = rt.streamOpenAIChatRound(withAITrim(ctx, trim), backend, model, currentMsgs, roundImage, slot, route, activeTools, writeEvent)
			}
		}
		if errored && emptyModel && !reportedError {
			break
		}
		if errored {
			return "", true
		}
		if roundText != "" {
			if allContent.Len() > 0 {
				allContent.WriteByte('\n')
			}
			allContent.WriteString(roundText)
		}
		if len(roundCalls) == 0 || execTools == nil || round+1 >= maxAgentToolRounds {
			break
		}
		openAIToolCalls := make([]map[string]any, 0, len(roundCalls))
		for i, tc := range roundCalls {
			id := strings.TrimSpace(tc.ID)
			if id == "" {
				id = fmt.Sprintf("call_%d_%d", round, i)
				roundCalls[i].ID = id
			}
			openAIToolCalls = append(openAIToolCalls, map[string]any{
				"id":   id,
				"type": "function",
				"function": map[string]any{
					"name":      tc.Name,
					"arguments": tc.Arguments,
				},
			})
		}
		currentMsgs = append(currentMsgs, map[string]any{
			"role":       "assistant",
			"content":    roundText,
			"tool_calls": openAIToolCalls,
		})
		currentMsgs = append(currentMsgs, execTools(roundCalls)...)
	}
	return strings.TrimSpace(allContent.String()), false
}

// agentAnswerMaxTokens caps one agent round. Without it mlx_lm.server falls back to 512 tokens and cuts long Thai answers mid-sentence.
const agentAnswerMaxTokens = 4096

func (rt *daemonRuntime) streamOpenAIChatRound(
	ctx context.Context,
	backend localAIBackend,
	model string,
	msgs []map[string]any,
	cleanB64 string,
	slot int,
	route agent.RouteDecision,
	tools []map[string]any,
	writeEvent func(map[string]any),
) (string, []agentToolCall, bool) {
	openAIMsgs := buildOpenAIMessages(msgs, cleanB64)
	payload := map[string]any{
		"model":       model,
		"messages":    openAIMsgs,
		"stream":      true,
		"temperature": 0.7,
		"top_p":       0.8,
		"max_tokens":  agentAnswerMaxTokens,
		// The last chunk then carries prompt, completion and cached-prefix token counts.
		"stream_options": map[string]any{"include_usage": true},
	}
	if backend.Provider == "llamacpp" {
		payload["id_slot"] = slot
		payload["cache_prompt"] = true
	}
	if modelSupportsThinking(model) && cleanB64 == "" {
		think := backend.Provider != "mlx" && route.Tier == agent.TierHigh
		if sampling, on := rt.env.qwen4ChatSampling(model); sampling != nil {
			think = on
			maps.Copy(payload, sampling)
		}
		// llama-server and mlx_lm.server only honour the toggle inside chat_template_kwargs.
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": think}
	}
	if len(tools) > 0 {
		payload["tools"] = tools
		payload["tool_choice"] = "auto"
	}

	req, err := rt.chatRequest(ctx, backend.Origin, model, payload)
	if err != nil {
		writeEvent(map[string]any{"type": "error", "code": "local_ai_unavailable", "message": err.Error()})
		return "", nil, true
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")

	var usage aiUsage
	var ttft time.Duration
	start := time.Now()
	defer func() { logAIRequest(ctx, "chat", model, usage, ttft, time.Since(start)) }()
	resp, err := rt.doModelStream(req, backend.Origin)
	if err != nil {
		writeEvent(map[string]any{
			"type":    "error",
			"code":    "local_ai_unavailable",
			"message": fmt.Sprintf("Local %s did not respond cleanly. No cloud fallback was used.", backend.Provider),
		})
		return "", nil, true
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusBadRequest && len(tools) > 0 && rt.env.AIProvider != "omlx" && ctx.Err() == nil {
			return "", nil, true
		}
		// The runtime's own reason (e.g. image sent to a model started without its mmproj).
		var failure struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&failure)
		msg := fmt.Sprintf("Local model service returned HTTP %d.", resp.StatusCode)
		if detail := strings.TrimSpace(failure.Error.Message); detail != "" && rt.env.AIProvider != "omlx" {
			msg += " " + detail
		}
		writeEvent(map[string]any{"type": "error", "code": "local_ai_status_error", "message": msg})
		return "", nil, true
	}

	var fullContent strings.Builder
	// A fixed array keeps each builder in place as interleaved calls arrive.
	var pendingCalls [maxToolCallsPerRound]struct {
		id              string
		name, arguments strings.Builder
	}
	cutAtLimit := false
	finished := false // [DONE] or a finish_reason: the model said it was through
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || !strings.HasPrefix(line, "data:") {
			continue
		}
		dataStr := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if dataStr == "" || dataStr == "[DONE]" {
			if dataStr == "[DONE]" {
				finished = true
				break
			}
			continue
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
					ToolCalls        []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *aiUsage `json:"usage"`
		}
		if json.Unmarshal([]byte(dataStr), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			writeEvent(map[string]any{"type": "error", "code": "model_error", "message": chunk.Error.Message})
			return "", nil, true
		}
		if len(chunk.Choices) > 0 {
			if fr := chunk.Choices[0].FinishReason; fr != nil && *fr != "" {
				finished = true
				cutAtLimit = *fr == "length"
			}
			d := chunk.Choices[0].Delta
			if ttft == 0 && (d.Content != "" || d.ReasoningContent != "" || d.Reasoning != "" || len(d.ToolCalls) > 0) {
				ttft = time.Since(start)
			}
			think := d.ReasoningContent
			if think == "" {
				think = d.Reasoning
			}
			if think != "" {
				writeEvent(map[string]any{"type": "thinking", "delta": think})
			}
			if d.Content != "" {
				fullContent.WriteString(d.Content)
				writeEvent(map[string]any{"type": "token", "delta": d.Content})
			}
			for _, tc := range d.ToolCalls {
				idx := max(tc.Index, 0)
				if idx >= maxToolCallsPerRound {
					writeEvent(map[string]any{"type": "error", "code": "model_bad_tool_call", "message": "The model sent more tool calls than one round allows."})
					return "", nil, true
				}
				call := &pendingCalls[idx]
				if tc.ID != "" {
					call.id = tc.ID
				}
				if call.name.Len()+call.arguments.Len()+len(tc.Function.Name)+len(tc.Function.Arguments) > maxToolCallBytes {
					writeEvent(map[string]any{"type": "error", "code": "model_bad_tool_call", "message": "The model sent a tool call larger than allowed."})
					return "", nil, true
				}
				call.name.WriteString(tc.Function.Name)
				call.arguments.WriteString(tc.Function.Arguments)
			}
		}
	}
	var validCalls []agentToolCall
	for i := range pendingCalls {
		tc := &pendingCalls[i]
		if strings.TrimSpace(tc.name.String()) != "" {
			validCalls = append(validCalls, agentToolCall{ID: tc.id, Name: tc.name.String(), Arguments: tc.arguments.String()})
		}
	}
	if err := scanner.Err(); err != nil {
		writeEvent(map[string]any{"type": "error", "code": "local_ai_stream_failed", "message": err.Error()})
		return "", nil, true
	}
	if !finished {
		// A connection cut mid-stream leaves a half-written answer or tool call: keep and run none of it (r1 item 271).
		writeEvent(map[string]any{"type": "error", "code": "model_stream_cut", "message": "The model's answer was cut off before it finished. Please try again."})
		return "", nil, true
	}
	if cutAtLimit {
		// Say so instead of ending silently mid-sentence.
		writeEvent(map[string]any{"type": "truncated", "reason": "length"})
	}
	if backend.Provider == "mlx" && strings.TrimSpace(fullContent.String()) == "" && len(validCalls) == 0 {
		writeEvent(map[string]any{"type": "error", "code": "empty_model_response", "message": "The local MLX model ended without producing an answer. Try a shorter prompt."})
		return "", nil, true
	}
	return strings.TrimSpace(fullContent.String()), validCalls, false
}

func (rt *daemonRuntime) runLocalSingleChat(
	ctx context.Context,
	backend localAIBackend,
	model string,
	msgs []map[string]any,
	formatSchema map[string]any,
	timeout time.Duration,
	extra map[string]any, // OpenAI request fields such as sampling, or nil
) (string, string, error) {
	if backend.Protocol != "openai" {
		return "", "", fmt.Errorf("ai: single chat needs an OpenAI-compatible backend, not %q", backend.Protocol)
	}
	if backend.Provider == "mlx" {
		est := estimateOpenAIRuneTokens(msgs)
		maxCtx := rt.env.maxMLXContextTokens()
		if est > maxCtx {
			return "", "", fmt.Errorf("prompt exceeds MLX context window (%d > %d tokens)", est, maxCtx)
		}
	}

	openAIMsgs := buildOpenAIMessages(msgs, "")
	payload := map[string]any{
		"model":    model,
		"messages": openAIMsgs,
		"stream":   false,
	}
	maps.Copy(payload, extra)
	if modelSupportsThinking(model) {
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	}
	if formatSchema != nil {
		payload["response_format"] = map[string]any{
			"type": "json_schema",
			"json_schema": map[string]any{
				"name":   "structured_output",
				"strict": true,
				"schema": formatSchema,
			},
		}
	}

	// Cancelled only on return: Do returns at the headers, and the body is read after. Both tries share the deadline.
	reqCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	doCall := func(bodyMap map[string]any) (*http.Response, error) {
		req, err := rt.chatRequest(reqCtx, backend.Origin, model, bodyMap)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		return pooledInferenceClient(rt.newAIHTTPClient(backend.Origin, timeout)).Do(req)
	}

	start := time.Now()
	resp, err := doCall(payload)
	if err == nil && resp.StatusCode == http.StatusBadRequest && formatSchema != nil && rt.env.AIProvider != "omlx" && reqCtx.Err() == nil {
		_ = resp.Body.Close()
		delete(payload, "response_format")
		resp, err = doCall(payload)
	}
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if rt.env.AIProvider == "omlx" {
			return "", "", fmt.Errorf("oMLX HTTP %d", resp.StatusCode)
		}
		errBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return "", "", fmt.Errorf("openai /v1/chat/completions HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(errBody)))
	}
	type chatText struct {
		Content          string `json:"content"`
		ReasoningContent string `json:"reasoning_content"`
		Reasoning        string `json:"reasoning"`
	}
	type choice struct {
		Message chatText `json:"message"`
		Delta   chatText `json:"delta"`
	}
	var parsed struct {
		Choices []choice `json:"choices"`
		Error   *struct {
			Message string `json:"message"`
		} `json:"error"`
		Usage aiUsage `json:"usage"`
	}
	var ttft time.Duration
	if payload["stream"] == true {
		// Streamed so that cancelling ctx closes the connection, and mlx_lm.server stops generating at its next write.
		var content, reasoningContent, reasoning strings.Builder
		done := false
		scanner := bufio.NewScanner(resp.Body)
		scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
		for parsed.Error == nil && scanner.Scan() {
			data, ok := strings.CutPrefix(strings.TrimSpace(scanner.Text()), "data:")
			if data = strings.TrimSpace(data); !ok || data == "" {
				continue
			}
			if done = data == "[DONE]"; done {
				break
			}
			var chunk struct {
				Choices []choice `json:"choices"`
				Error   *struct {
					Message string `json:"message"`
				} `json:"error"`
				Usage aiUsage `json:"usage"`
			}
			if json.Unmarshal([]byte(data), &chunk) != nil {
				continue
			}
			parsed.Error = chunk.Error
			if chunk.Usage != (aiUsage{}) {
				parsed.Usage = chunk.Usage
			}
			if len(chunk.Choices) > 0 {
				d := chunk.Choices[0].Delta
				if ttft == 0 && (d.Content != "" || d.ReasoningContent != "" || d.Reasoning != "") {
					ttft = time.Since(start)
				}
				content.WriteString(d.Content)
				reasoningContent.WriteString(d.ReasoningContent)
				reasoning.WriteString(d.Reasoning)
			}
		}
		if err := scanner.Err(); err != nil {
			return "", "", err
		}
		if !done && parsed.Error == nil {
			return "", "", errors.New("openai stream ended before [DONE]")
		}
		parsed.Choices = []choice{{Message: chatText{
			Content: content.String(), ReasoningContent: reasoningContent.String(), Reasoning: reasoning.String(),
		}}}
	} else if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", "", err
	}
	if ttft == 0 {
		ttft = time.Since(start) // not streamed: the first token arrives with the whole answer
	}
	logAIRequest(ctx, "single_chat", model, parsed.Usage, ttft, time.Since(start))
	if parsed.Error != nil && parsed.Error.Message != "" {
		return "", "", errors.New(parsed.Error.Message)
	}
	if len(parsed.Choices) == 0 {
		return "", "", errors.New("empty completion choices")
	}
	msg := parsed.Choices[0].Message
	think := msg.ReasoningContent
	if think == "" {
		think = msg.Reasoning
	}
	return strings.TrimSpace(msg.Content), strings.TrimSpace(think), nil
}

func (rt *daemonRuntime) embedTextsBackend(ctx context.Context, backend localAIBackend, model string, texts []string) ([][]float32, bool) {
	if len(texts) == 0 {
		return nil, false
	}
	// Background indexing and RAG need the same check even without a gated context.
	// Do checks individual inputs and identifiers split across the batch.
	var vectors [][]float32
	var ok bool
	if err := phiguard.Do(texts, func() error {
		vectors, ok = rt.embedScreenedTexts(ctx, backend, model, texts)
		return nil
	}); err != nil {
		return nil, false
	}
	return vectors, ok
}

const interactiveMLXEmbedTimeout = 8 * time.Second

type queryEmbeddingCache struct {
	mu     sync.Mutex
	keys   map[string]*list.Element
	recent list.List
}

type queryEmbedding struct {
	key    string
	vector []float32
}

func (c *queryEmbeddingCache) get(key string) []float32 {
	c.mu.Lock()
	defer c.mu.Unlock()
	if e := c.keys[key]; e != nil {
		c.recent.MoveToFront(e)
		return slices.Clone(e.Value.(queryEmbedding).vector)
	}
	return nil
}

func (c *queryEmbeddingCache) put(key string, vector []float32) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.keys == nil {
		c.keys = make(map[string]*list.Element)
	}
	if e := c.keys[key]; e != nil {
		c.recent.MoveToFront(e)
		return
	}
	c.keys[key] = c.recent.PushFront(queryEmbedding{key, slices.Clone(vector)})
	if c.recent.Len() > 256 {
		delete(c.keys, c.recent.Remove(c.recent.Back()).(queryEmbedding).key)
	}
}

type interactiveEmbedCtxKey struct{}

// withInteractiveEmbed marks ctx as a user-facing interactive query embedding call so
// background 1-chunk indexing jobs do not inherit the interactive timeout or pressure skip.
func withInteractiveEmbed(ctx context.Context) context.Context {
	return context.WithValue(ctx, interactiveEmbedCtxKey{}, true)
}

func isInteractiveEmbed(ctx context.Context) bool {
	v, _ := ctx.Value(interactiveEmbedCtxKey{}).(bool)
	return v
}

func (rt *daemonRuntime) embedScreenedTexts(ctx context.Context, backend localAIBackend, model string, texts []string) ([][]float32, bool) {
	if backend.Protocol == mlxEmbedProtocol {
		if rt.dataFactory == nil {
			return nil, false
		}
		callCtx := ctx
		var cancel context.CancelFunc
		var cacheKey string
		if isInteractiveEmbed(ctx) {
			if ctx.Err() != nil {
				return nil, false
			}
			if len(texts) == 1 && len(texts[0]) <= 4096 && strings.TrimSpace(texts[0]) != "" {
				cacheKey = backend.ModelPath + "\x00" + texts[0]
				if v := rt.queryEmbeddings.get(cacheKey); v != nil {
					return [][]float32{v}, true
				}
			}
			if level := rt.currentMemoryPressure(); level >= memoryPressureWarn && !rt.dataFactory.WorkerWarm("embed") {
				log.Printf("obserpd ai: skipping cold embed (memory pressure level %d)", level)
				return nil, false
			}
			timeout := interactiveMLXEmbedTimeout
			if rt.interactiveEmbedTimeout > 0 {
				timeout = rt.interactiveEmbedTimeout
			}
			callCtx, cancel = context.WithTimeout(ctx, timeout)
			defer cancel()
		}
		var (
			vecs [][]float32
			err  error
		)
		if rt.mlxEmbedFn != nil {
			vecs, err = rt.mlxEmbedFn(callCtx, backend.ModelPath, texts)
		} else {
			vecs, err = rt.dataFactory.EmbedMLX(callCtx, backend.ModelPath, texts)
		}
		if err != nil {
			log.Printf("obserpd ai: mlx embedding %s: %v", model, err)
			return nil, false
		}
		if len(vecs) != len(texts) {
			return nil, false
		}
		for _, v := range vecs {
			if len(v) < 16 || len(v) > 4096 {
				return nil, false
			}
		}
		if cacheKey != "" {
			rt.queryEmbeddings.put(cacheKey, vecs[0])
		}
		return vecs, true
	}
	if backend.Protocol != "openai" || backend.Origin == "" || model == "" {
		return nil, false
	}
	payload, err := json.Marshal(map[string]any{
		"model": model,
		"input": texts,
	})
	if err != nil {
		return nil, false
	}
	req, err := phiguard.ModelRequest(ctx, http.MethodPost, backend.Origin+"/v1/embeddings", payload) // the whole final request on a gated path (D3i)
	if err != nil {
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := pooledInferenceClient(rt.newAIHTTPClient(backend.Origin, 30*time.Second)).Do(req)
	if err != nil {
		return nil, false
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var parsed struct {
		Data []struct {
			Index     int       `json:"index"`
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if json.NewDecoder(resp.Body).Decode(&parsed) != nil || len(parsed.Data) != len(texts) {
		return nil, false
	}
	vecs := make([][]float32, len(texts))
	for i, item := range parsed.Data {
		idx := item.Index
		if idx < 0 || idx >= len(texts) {
			idx = i
		}
		if len(item.Embedding) < 16 || len(item.Embedding) > 4096 {
			return nil, false
		}
		vecs[idx] = item.Embedding
	}
	for _, v := range vecs {
		if len(v) < 16 {
			return nil, false
		}
	}
	return vecs, true
}

func (rt *daemonRuntime) localModelsDir() (string, error) {
	base := strings.TrimSpace(rt.dataDir)
	if base != "" {
		return filepath.Join(filepath.Clean(base), "models"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", errors.New("cannot resolve models directory")
	}
	return filepath.Join(home, ".local", "share", "obserp", "models"), nil
}

func (rt *daemonRuntime) hfClientAndBase() (*http.Client, string) {
	base := strings.TrimSpace(rt.hfBaseURL)
	if base == "" {
		base = defaultHuggingFaceBaseURL
	}
	base = strings.TrimRight(base, "/")
	if rt.hfHTTPClient != nil {
		return rt.hfHTTPClient, base
	}
	// No whole-request Timeout: it also bounds the body, and a 17 GB model outlasts any fixed
	// budget. The transport bounds connect and headers; hfStallTimeout bounds a silent body.
	return &http.Client{Transport: hfTransport, CheckRedirect: hfCheckRedirect}, base
}

var hfTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   15 * time.Second,
	ResponseHeaderTimeout: 60 * time.Second,
	ForceAttemptHTTP2:     true,
}

// hfStallTimeout aborts a download whose body delivers no bytes for this long.
var hfStallTimeout = 2 * time.Minute

func hfCheckRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("too many redirects")
	}
	host := strings.ToLower(strings.TrimSpace(req.URL.Hostname()))
	if !strings.EqualFold(req.URL.Scheme, "https") {
		return errors.New("huggingface download requires HTTPS")
	}
	if host == "huggingface.co" || strings.HasSuffix(host, ".huggingface.co") || strings.HasSuffix(host, ".hf.co") {
		return nil
	}
	return fmt.Errorf("refusing redirect to untrusted host %q", host)
}

func hfNewRequest(ctx context.Context, rawURL string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	if tok := strings.TrimSpace(os.Getenv("HF_TOKEN")); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	return req, nil
}

func hfStatusError(what string, code int) error {
	switch code {
	case http.StatusUnauthorized, http.StatusForbidden:
		return fmt.Errorf("Hugging Face refused %s (HTTP %d): the repo is gated or private; accept its licence and set HF_TOKEN", what, code)
	case http.StatusNotFound:
		return fmt.Errorf("Hugging Face has no such %s (HTTP 404): check the repo and file name", what)
	}
	return fmt.Errorf("Hugging Face %s returned HTTP %d", what, code)
}

// linkedSHA256 returns the LFS SHA-256 Hugging Face sends as X-Linked-Etag. It is on the
// huggingface.co redirect, not on the CDN response the client hands back, so walk the chain.
func linkedSHA256(resp *http.Response) string {
	for resp != nil {
		if tag := strings.Trim(strings.TrimSpace(resp.Header.Get("X-Linked-Etag")), `"`); shaHexRe.MatchString(tag) {
			return strings.ToLower(tag)
		}
		if resp.Request == nil {
			break
		}
		resp = resp.Request.Response
	}
	return ""
}

func fileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func isAllowedMLXRepoFile(name string) bool {
	if name == "" || strings.Contains(name, "..") || strings.Contains(name, "/") || strings.Contains(name, "\\") {
		return false
	}
	switch name {
	case "config.json", "tokenizer.json", "tokenizer_config.json", "special_tokens_map.json",
		"generation_config.json", "vocab.json", "merges.txt", "added_tokens.json", "model.safetensors.index.json",
		// Gemma 4 and Qwen 3.8 MLX repos keep the chat template, processors and SentencePiece vocab here.
		"chat_template.jinja", "preprocessor_config.json", "processor_config.json",
		"video_preprocessor_config.json", "tokenizer.model", "sentencepiece.bpe.model":
		return true
	}
	return strings.HasSuffix(name, ".safetensors") || strings.HasSuffix(name, ".tiktoken")
}

func (rt *daemonRuntime) listInstalledLocalModels() ([]installedLocalModel, error) {
	dir, err := rt.localModelsDir()
	if err != nil {
		return nil, err
	}
	manDir := filepath.Join(dir, "manifests")
	entries, err := os.ReadDir(manDir)
	if os.IsNotExist(err) {
		return []installedLocalModel{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := make([]installedLocalModel, 0, len(entries))
	for _, ent := range entries {
		if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
			continue
		}
		raw, rErr := os.ReadFile(filepath.Join(manDir, ent.Name()))
		if rErr != nil {
			continue
		}
		var item installedLocalModel
		if json.Unmarshal(raw, &item) != nil || !localIDRe.MatchString(item.ID) {
			continue
		}
		if _, sErr := os.Stat(item.Path); sErr != nil {
			continue
		}
		out = append(out, item)
	}
	slices.SortFunc(out, func(a, b installedLocalModel) int {
		return strings.Compare(a.ID, b.ID)
	})
	return out, nil
}

func (rt *daemonRuntime) listHFDownloads() []map[string]any {
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	out := make([]map[string]any, 0, len(rt.aiDownloads))
	for _, job := range rt.aiDownloads {
		out = append(out, job.view())
	}
	slices.SortFunc(out, func(a, b map[string]any) int {
		return strings.Compare(stringValue(a["id"]), stringValue(b["id"]))
	})
	return out
}

func (rt *daemonRuntime) handleAIModels(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		switch r.Method {
		case http.MethodGet:
			installed, err := rt.listInstalledLocalModels()
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "models_list_failed", "message": err.Error()})
				return
			}
			var cachedIDs []string
			if !rt.mobileMode && bundle.CheckLocalModels() == nil {
				cached, _ := datafactory.DiscoverLocalMLXModels()
				for _, entry := range curatedHFCatalog {
					if entry.Provider == "mlx" && slices.ContainsFunc(cached, func(m datafactory.LocalMLXModel) bool { return m.Repo == entry.HFRepo }) {
						cachedIDs = append(cachedIDs, entry.ID)
					}
				}
			}
			modelsDir, _ := rt.localModelsDir()
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
				"catalog":     curatedHFCatalog,
				"cached_ids":  cachedIDs,
				"installed":   installed,
				"downloads":   rt.listHFDownloads(),
				"runtimes":    rt.detectLocalRuntimes(ctx),
				"models_dir":  modelsDir,
				"can_manage":  actor.Role() == erpwire.Owner || actor.Role() == erpwire.Admin,
				"mobile_mode": rt.mobileMode,
			})
		case http.MethodDelete:
			if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
				rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Owner or admin role required."})
				return
			}
			id := strings.TrimSpace(r.URL.Query().Get("id"))
			if !localIDRe.MatchString(id) {
				rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_model_id"})
				return
			}
			// Model files sit on a case-insensitive volume, so ids that differ only in case name the same
			// files: every reservation (active runtime, removal, download) matches any spelling.
			key := strings.ToLower(id)
			rt.aiMu.Lock()
			if rt.aiManaged != nil && rt.aiManaged.isAlive() && strings.EqualFold(rt.aiManaged.ModelID, id) {
				rt.aiMu.Unlock()
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "model_in_use", "message": "Stop the active runtime before removing this model."})
				return
			}
			if rt.aiStarting == key {
				rt.aiMu.Unlock()
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "model_in_use", "message": "This model is starting. Wait for the start to finish before removing it."})
				return
			}
			if _, busy := rt.aiRemoving[key]; busy {
				rt.aiMu.Unlock()
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "model_removing", "message": id + " is already being removed."})
				return
			}
			// The id stays reserved until its files are gone, so a pull of the same id cannot
			// start writing files that this removal would then delete.
			if rt.aiRemoving == nil {
				rt.aiRemoving = make(map[string]struct{})
			}
			rt.aiRemoving[key] = struct{}{}
			job := rt.aiDownloads[key]
			delete(rt.aiDownloads, key)
			rt.aiMu.Unlock()
			defer func() {
				rt.aiMu.Lock()
				delete(rt.aiRemoving, key)
				rt.aiMu.Unlock()
			}()
			if job != nil {
				job.cancel() // deleting a model that is still downloading cancels the pull
				<-job.done   // and waits until that pull writes nothing more
			}
			if rt.onModelRemoval != nil {
				rt.onModelRemoval(id)
			}

			dir, err := rt.localModelsDir()
			if err != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "models_dir_failed"})
				return
			}
			left, removeErr := removeModelFiles(dir, id)
			if removeErr != nil {
				rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "remove_failed", "message": "Some files of " + id + " could not be removed. Check the models folder permissions and try again."})
				return
			}
			if len(left) > 0 {
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]any{
					"error":   "unexpected_files_left",
					"message": "Removed " + id + " but left what obserp did not create in the models folder: " + strings.Join(left, ", ") + ". Remove it yourself if it is not needed.",
					"left":    left,
				})
				return
			}
			rpcutil.WriteJSON(w, http.StatusOK, map[string]any{"ok": true, "id": id})
		default:
			rpcutil.RequireMethod(w, r, http.MethodGet, http.MethodDelete)
		}
	}
}

// removeModelFiles deletes only what a pull of id writes: the GGUF, its .part, the manifest, and
// the MLX weight and tokenizer files in mlx/<id> and its staging folder. A directory where one of those
// files belongs, or any other file in an MLX folder, is left and returned relative to dir.
func removeModelFiles(dir, id string) (left []string, err error) {
	for _, rel := range []string{"gguf/" + id + ".gguf", "gguf/" + id + ".gguf.part", "manifests/" + id + ".json"} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		info, lErr := os.Lstat(p)
		switch {
		case os.IsNotExist(lErr):
		case lErr != nil:
			err = errors.Join(err, lErr)
		case info.IsDir():
			left = append(left, rel)
		default:
			err = errors.Join(err, os.Remove(p))
		}
	}
	for _, rel := range []string{"mlx/" + id, "mlx/" + mlxStagingName(id)} {
		p := filepath.Join(dir, filepath.FromSlash(rel))
		info, lErr := os.Lstat(p)
		switch {
		case os.IsNotExist(lErr):
			continue
		case lErr != nil:
			err = errors.Join(err, lErr)
			continue
		case !info.IsDir():
			left = append(left, rel)
			continue
		}
		entries, rErr := os.ReadDir(p)
		if rErr != nil {
			err = errors.Join(err, rErr)
			continue
		}
		kept := false
		for _, e := range entries {
			// A shard still downloading is <name>.part inside the folder.
			if e.Type().IsRegular() && isAllowedMLXRepoFile(strings.TrimSuffix(e.Name(), ".part")) {
				err = errors.Join(err, os.Remove(filepath.Join(p, e.Name())))
			} else {
				left = append(left, rel+"/"+e.Name())
				kept = true
			}
		}
		if !kept {
			err = errors.Join(err, os.Remove(p))
		}
	}
	return left, err
}

const mobileNoLocalRuntimeMessage = "This phone or tablet cannot run local models. Install and start models on the desktop obserp, then connect to it over Tailscale."

type pullHFModelRequest struct {
	CatalogID string `json:"catalog_id"`
	ID        string `json:"id"`
	Provider  string `json:"provider"`
	Role      string `json:"role"`
	HFRepo    string `json:"hf_repo"`
	HFFile    string `json:"hf_file"`
}

func resolvePullSpec(req pullHFModelRequest) (hfCatalogModel, error) {
	if cid := strings.TrimSpace(req.CatalogID); cid != "" {
		for _, item := range curatedHFCatalog {
			if item.ID == cid {
				return item, nil
			}
		}
		return hfCatalogModel{}, errors.New("unknown curated Hugging Face catalog id")
	}
	repo := strings.TrimSpace(req.HFRepo)
	if !hfRepoRe.MatchString(repo) || strings.Contains(repo, "..") {
		return hfCatalogModel{}, errors.New("invalid Hugging Face repo (expected owner/repo)")
	}
	provider := strings.ToLower(strings.TrimSpace(req.Provider))
	if provider == "" {
		if strings.TrimSpace(req.HFFile) != "" {
			provider = "llamacpp"
		} else {
			provider = "mlx"
		}
	}
	if provider != "llamacpp" && provider != "mlx" {
		return hfCatalogModel{}, errors.New("provider must be llamacpp or mlx")
	}
	file := strings.TrimSpace(req.HFFile)
	if provider == "llamacpp" {
		if !hfFileRe.MatchString(file) || strings.Contains(file, "..") {
			return hfCatalogModel{}, errors.New("llamacpp pull requires a valid .gguf filename")
		}
	}
	id := strings.TrimSpace(req.ID)
	if id == "" {
		id = strings.ReplaceAll(strings.ToLower(repo), "/", "-")
		if provider == "llamacpp" {
			base := strings.TrimSuffix(file, ".gguf")
			id = strings.ToLower(base)
		}
	}
	if !localIDRe.MatchString(id) {
		return hfCatalogModel{}, errors.New("invalid local model id")
	}
	role := strings.ToLower(strings.TrimSpace(req.Role))
	if role != "embedding" {
		role = "chat"
	}
	return hfCatalogModel{
		ID:       id,
		Label:    repo,
		Provider: provider,
		Role:     role,
		HFRepo:   repo,
		HFFile:   file,
	}, nil
}

func (rt *daemonRuntime) handleAIModelsPull(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		_, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Only owners or admins can download local AI models."})
			return
		}
		if rt.mobileMode {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "mobile_no_local_runtime", "message": mobileNoLocalRuntimeMessage})
			return
		}
		if bundle.DirectMLXOnly() {
			rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "direct_mlx_only", "message": "Select a trusted installed MLX model in the assistant. It starts on demand."})
			return
		}
		var req pullHFModelRequest
		if err := rpcutil.DecodeJSON(r, 16*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		spec, err := resolvePullSpec(req)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_model_spec", "message": err.Error()})
			return
		}
		if spec.Provider == "mlx" && (runtime.GOOS != "darwin" || runtime.GOARCH != "arm64") {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "mlx_apple_silicon_only", "message": "Native MLX models require Apple Silicon macOS (darwin/arm64)."})
			return
		}
		modelsDir, err := rt.localModelsDir()
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "models_dir_failed", "message": err.Error()})
			return
		}

		dlCtx, dlCancel := context.WithCancel(context.Background())
		job := &hfDownloadJob{
			ID:        spec.ID,
			Provider:  spec.Provider,
			Role:      spec.Role,
			HFRepo:    spec.HFRepo,
			HFFile:    spec.HFFile,
			Status:    "downloading",
			UpdatedAt: nowFn().UTC().Format(time.RFC3339),
			cancel:    dlCancel,
			done:      make(chan struct{}),
		}
		key := strings.ToLower(spec.ID) // reservations ignore case, as in the delete handler
		rt.aiMu.Lock()
		if _, busy := rt.aiRemoving[key]; busy {
			rt.aiMu.Unlock()
			dlCancel()
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "model_removing", "message": spec.ID + " is being removed. Pull it again when the removal finishes."})
			return
		}
		if rt.aiDownloads == nil {
			rt.aiDownloads = make(map[string]*hfDownloadJob)
		}
		if existing := rt.aiDownloads[key]; existing != nil {
			existing.mu.RLock()
			busy := existing.Status == "downloading" || existing.Status == "verifying"
			existing.mu.RUnlock()
			if busy {
				rt.aiMu.Unlock()
				dlCancel()
				rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "download_in_progress", "message": "Download already running for " + spec.ID})
				return
			}
		}
		rt.aiDownloads[key] = job
		rt.aiMu.Unlock()
		accepted := job.view() // the reply describes the job as accepted; the download changes it from here on

		go rt.executeHFDownload(dlCtx, modelsDir, spec, job, nowFn)

		rpcutil.WriteJSON(w, http.StatusAccepted, map[string]any{
			"ok":  true,
			"job": accepted,
		})
	}
}

func (rt *daemonRuntime) executeHFDownload(ctx context.Context, modelsDir string, spec hfCatalogModel, job *hfDownloadJob, nowFn func() time.Time) {
	defer close(job.done)
	failJob := func(err error) {
		job.mu.Lock()
		job.Status = "failed"
		job.Error = err.Error()
		job.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
		job.mu.Unlock()
	}

	if spec.Provider == "mlx" {
		if err := rt.downloadHFMLXModel(ctx, modelsDir, spec, job, nowFn); err != nil {
			failJob(err)
			return
		}
	} else {
		if err := rt.downloadHFGGUFModel(ctx, modelsDir, spec, job, nowFn); err != nil {
			failJob(err)
			return
		}
	}
}

// downloadHFFileVerified streams fileURL to destPath through destPath+".part". An interrupted
// transfer leaves the .part behind and the next call resumes it with an HTTP Range request,
// but only when a SHA-256 for the whole file is known, so a spliced file is always verified.
func downloadHFFileVerified(
	ctx context.Context,
	client *http.Client,
	fileURL, destPath, expectedSHA string,
	requireGGUFMagic bool,
	progressFn func(done, total int64),
) (int64, string, error) {
	dlCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	stall := time.AfterFunc(hfStallTimeout, cancel)
	defer stall.Stop()
	stalledOr := func(err error) error {
		if ctx.Err() == nil && dlCtx.Err() != nil {
			return fmt.Errorf("download stalled (no data for %s); retry to resume", hfStallTimeout)
		}
		return err
	}

	tmpPath := destPath + ".part"
	var resumeFrom int64
	if info, err := os.Stat(tmpPath); err == nil && info.Mode().IsRegular() {
		resumeFrom = info.Size()
	}

	var resp *http.Response
	for {
		req, err := hfNewRequest(dlCtx, fileURL)
		if err != nil {
			return 0, "", err
		}
		if resumeFrom > 0 {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-", resumeFrom))
		}
		if resp, err = client.Do(req); err != nil {
			return 0, "", stalledOr(err)
		}
		if expectedSHA == "" {
			expectedSHA = linkedSHA256(resp)
		}
		if resp.StatusCode == http.StatusOK {
			resumeFrom = 0 // the server ignored Range and sent the whole file
			break
		}
		if resumeFrom > 0 && resp.StatusCode == http.StatusPartialContent && expectedSHA != "" &&
			strings.HasPrefix(resp.Header.Get("Content-Range"), fmt.Sprintf("bytes %d-", resumeFrom)) {
			break
		}
		_ = resp.Body.Close()
		if resumeFrom == 0 {
			return 0, "", hfStatusError("download", resp.StatusCode)
		}
		// The partial file cannot be continued or verified (416, no checksum): start clean.
		_ = os.Remove(tmpPath)
		resumeFrom = 0
	}
	defer resp.Body.Close()

	flags := os.O_CREATE | os.O_RDWR
	if resumeFrom == 0 {
		flags |= os.O_TRUNC
	}
	f, err := os.OpenFile(tmpPath, flags, 0o600)
	if err != nil {
		return 0, "", err
	}
	discard := func() {
		_ = f.Close()
		_ = os.Remove(tmpPath)
	}
	h := sha256.New()
	if resumeFrom > 0 {
		// Re-hash what is already on disk; this also leaves the write offset at resumeFrom.
		if n, cErr := io.CopyN(h, f, resumeFrom); cErr != nil || n != resumeFrom {
			discard()
			return 0, "", errors.New("partial download could not be read back; retry to start over")
		}
	}

	total := int64(-1)
	if resp.ContentLength >= 0 {
		total = resumeFrom + resp.ContentLength
	}
	written := resumeFrom
	buf := make([]byte, 256*1024)
	for {
		n, rErr := resp.Body.Read(buf)
		if n > 0 {
			stall.Reset(hfStallTimeout)
			if _, wErr := f.Write(buf[:n]); wErr != nil {
				discard()
				return 0, "", wErr
			}
			_, _ = h.Write(buf[:n])
			written += int64(n)
			if progressFn != nil {
				progressFn(written, total)
			}
		}
		if rErr == io.EOF {
			break
		}
		if rErr != nil {
			_ = f.Close() // keep the .part: the next pull resumes from here
			return 0, "", stalledOr(rErr)
		}
	}

	if requireGGUFMagic {
		var head [4]byte
		if _, rErr := f.ReadAt(head[:], 0); rErr != nil || string(head[:]) != "GGUF" {
			discard()
			return 0, "", errors.New("downloaded file does not have a valid GGUF magic header")
		}
	}

	sum := hex.EncodeToString(h.Sum(nil))
	if expectedSHA != "" && !strings.EqualFold(expectedSHA, sum) {
		discard()
		return 0, "", fmt.Errorf("SHA-256 checksum mismatch (got %s, want %s)", sum, expectedSHA)
	}

	if err := f.Sync(); err != nil {
		discard()
		return 0, "", err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return 0, "", err
	}
	if err := os.Rename(tmpPath, destPath); err != nil {
		_ = os.Remove(tmpPath)
		return 0, "", err
	}
	return written, sum, nil
}

func (rt *daemonRuntime) downloadHFGGUFModel(ctx context.Context, modelsDir string, spec hfCatalogModel, job *hfDownloadJob, nowFn func() time.Time) error {
	ggufDir := filepath.Join(modelsDir, "gguf")
	manDir := filepath.Join(modelsDir, "manifests")
	if err := os.MkdirAll(ggufDir, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(manDir, 0o700); err != nil {
		return err
	}
	client, base := rt.hfClientAndBase()
	fileURL := fmt.Sprintf("%s/%s/resolve/%s/%s", base, spec.HFRepo, spec.rev(), url.PathEscape(spec.HFFile))
	destPath := filepath.Join(ggufDir, spec.ID+".gguf")

	size, sum, err := downloadHFFileVerified(ctx, client, fileURL, destPath, "", true, func(done, total int64) {
		job.mu.Lock()
		job.BytesDownloaded = done
		job.TotalBytes = total
		job.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
		job.mu.Unlock()
	})
	if err != nil {
		return err
	}

	manifest := installedLocalModel{
		ID:         spec.ID,
		Provider:   "llamacpp",
		Role:       spec.Role,
		HFRepo:     spec.HFRepo,
		HFFile:     spec.HFFile,
		Path:       destPath,
		SizeBytes:  size,
		SHA256:     sum,
		VerifiedAt: nowFn().UTC().Format(time.RFC3339),
	}
	rawMan, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(manDir, spec.ID+".json"), rawMan, 0o600); err != nil {
		return err
	}
	job.mu.Lock()
	job.Status = "ready"
	job.BytesDownloaded = size
	job.TotalBytes = size
	job.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
	job.mu.Unlock()
	return nil
}

func (rt *daemonRuntime) downloadHFMLXModel(ctx context.Context, modelsDir string, spec hfCatalogModel, job *hfDownloadJob, nowFn func() time.Time) error {
	mlxRoot := filepath.Join(modelsDir, "mlx")
	manDir := filepath.Join(modelsDir, "manifests")
	if err := os.MkdirAll(mlxRoot, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(manDir, 0o700); err != nil {
		return err
	}
	client, base := rt.hfClientAndBase()
	treeURL := fmt.Sprintf("%s/api/models/%s/tree/%s", base, spec.HFRepo, spec.rev())
	req, err := hfNewRequest(ctx, treeURL)
	if err != nil {
		return err
	}
	res, err := client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return hfStatusError("repository listing", res.StatusCode)
	}
	var tree []struct {
		Type string `json:"type"`
		Path string `json:"path"`
		Size int64  `json:"size"`
		LFS  *struct {
			OID string `json:"oid"`
		} `json:"lfs"`
	}
	if err := json.NewDecoder(res.Body).Decode(&tree); err != nil {
		return err
	}
	type fileTarget struct {
		Name string
		Size int64
		SHA  string
	}
	var targets []fileTarget
	var totalBytes int64
	for _, entry := range tree {
		if entry.Type != "file" || !isAllowedMLXRepoFile(entry.Path) {
			continue
		}
		sha := ""
		if entry.LFS != nil && shaHexRe.MatchString(entry.LFS.OID) {
			sha = strings.ToLower(entry.LFS.OID)
		}
		targets = append(targets, fileTarget{Name: entry.Path, Size: entry.Size, SHA: sha})
		totalBytes += entry.Size
	}
	if len(targets) == 0 {
		return errors.New("no valid MLX files found in repository")
	}

	partDir := filepath.Join(mlxRoot, mlxStagingName(spec.ID))
	finalDir := filepath.Join(mlxRoot, spec.ID)
	// partDir survives a failed pull so a retry keeps every weight shard that already verified.
	if err := os.MkdirAll(partDir, 0o700); err != nil {
		return err
	}
	var completedSoFar int64
	for _, t := range targets {
		dest := filepath.Join(partDir, t.Name)
		if t.SHA != "" && fileSHA256(dest) == t.SHA {
			completedSoFar += t.Size
			continue
		}
		fURL := fmt.Sprintf("%s/%s/resolve/%s/%s", base, spec.HFRepo, spec.rev(), url.PathEscape(t.Name))
		size, _, dErr := downloadHFFileVerified(ctx, client, fURL, dest, t.SHA, false, func(done, _ int64) {
			job.mu.Lock()
			job.BytesDownloaded = completedSoFar + done
			job.TotalBytes = totalBytes
			job.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
			job.mu.Unlock()
		})
		if dErr != nil {
			return dErr
		}
		completedSoFar += size
	}
	cfgBytes, err := os.ReadFile(filepath.Join(partDir, "config.json"))
	if err != nil || !json.Valid(cfgBytes) {
		_ = os.RemoveAll(partDir)
		return errors.New("MLX repository missing valid config.json")
	}
	_ = os.RemoveAll(finalDir)
	if err := os.Rename(partDir, finalDir); err != nil {
		_ = os.RemoveAll(partDir)
		return err
	}

	manifest := installedLocalModel{
		ID:         spec.ID,
		Provider:   "mlx",
		Role:       spec.Role,
		HFRepo:     spec.HFRepo,
		Revision:   spec.Revision,
		Path:       finalDir,
		SizeBytes:  completedSoFar,
		VerifiedAt: nowFn().UTC().Format(time.RFC3339),
	}
	rawMan, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(manDir, spec.ID+".json"), rawMan, 0o600); err != nil {
		return err
	}
	job.mu.Lock()
	job.Status = "ready"
	job.BytesDownloaded = completedSoFar
	job.TotalBytes = completedSoFar
	job.UpdatedAt = nowFn().UTC().Format(time.RFC3339)
	job.mu.Unlock()
	return nil
}

func (rt *daemonRuntime) cancelHFDownloads() {
	rt.aiMu.Lock()
	defer rt.aiMu.Unlock()
	for _, job := range rt.aiDownloads {
		if job != nil && job.cancel != nil {
			job.cancel()
		}
	}
}

func (rt *daemonRuntime) stopManagedAIRuntime() {
	rt.aiMu.Lock()
	m := rt.aiManaged
	rt.aiManaged = nil
	rt.aiMu.Unlock()
	rt.aiSeats.resident.CompareAndSwap(m, nil)
	if m == nil {
		return
	}
	defer rt.releaseMachineChat() // after the server has exited
	if m.cmd != nil && m.cmd.Process != nil {
		if err := m.cmd.Process.Signal(syscall.SIGTERM); err != nil {
			_ = m.cmd.Process.Kill() // Windows cannot deliver SIGTERM
		}
		select {
		case <-m.done:
		case <-time.After(3 * time.Second):
			_ = m.cmd.Process.Kill()
			<-m.done
		}
	}
}

func reserveLoopbackPort(preferred int) (string, error) {
	if preferred > 0 {
		if ln, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", preferred)); err == nil {
			addr := ln.Addr().String()
			_ = ln.Close()
			return addr, nil
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr, nil
}

var aiRuntimeReadyTimeout = 120 * time.Second

// probeManagedRuntime is a var so tests can stand in for a runtime's readiness endpoint.
var probeManagedRuntime = probeLoopbackEndpointOK

// tailBuffer keeps the last max bytes written. The child process writes it from a pipe
// goroutine while the start handler reads it, so every access takes the lock.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (b *tailBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.buf = append(b.buf, p...)
	if over := len(b.buf) - b.max; over > 0 {
		b.buf = b.buf[over:]
	}
	return len(p), nil
}

func (b *tailBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.TrimSpace(strings.ToValidUTF8(string(b.buf), ""))
}

// Summary condenses runtime output for an error toast: llama-server's error-level lines
// when it logged any, otherwise the end of the output (a Python traceback ends with the cause).
func (b *tailBuffer) Summary() string {
	text := b.String()
	var errs []string
	for _, line := range strings.Split(text, "\n") {
		if _, msg, ok := strings.Cut(line, " E "); ok {
			if msg = strings.TrimSpace(msg); msg != "" && !slices.Contains(errs, msg) && len(errs) < 3 {
				errs = append(errs, msg)
			}
		}
	}
	if len(errs) > 0 {
		text = strings.Join(errs, "; ")
		if len(text) > 600 {
			text = text[:600]
		}
	} else if len(text) > 600 {
		text = text[len(text)-600:]
	}
	if text = strings.TrimSpace(strings.ToValidUTF8(text, "")); text == "" {
		return ""
	}
	return "Last output: " + text
}

// startManagedProcess starts cmd and waits until probeURL answers. code "" means ready,
// "cancelled" means the caller went away; otherwise status, code and detail describe the
// failure, with the runtime's own output so the user sees why a model would not load.
func startManagedProcess(ctx context.Context, cmd *exec.Cmd, probeURL string) (exited chan struct{}, status int, code, detail string) {
	stderrBuf := &tailBuffer{max: 8192}
	// A caller that set its own writers (the MLX server's request log) keeps them.
	if cmd.Stdout == nil {
		cmd.Stdout = io.Discard
	}
	if cmd.Stderr == nil {
		cmd.Stderr = stderrBuf
	} else {
		cmd.Stderr = io.MultiWriter(stderrBuf, cmd.Stderr)
	}
	if err := cmd.Start(); err != nil {
		return nil, http.StatusServiceUnavailable, "runtime_start_failed", err.Error()
	}
	done := make(chan struct{}) // not the named result: the goroutine must close this exact channel
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	// A 27B GGUF takes over a minute to map and warm up on a cold disk cache.
	deadline := time.Now().Add(aiRuntimeReadyTimeout)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return nil, http.StatusServiceUnavailable, "runtime_exited", "Local runtime exited during startup. " + stderrBuf.Summary()
		case <-ctx.Done():
			_ = cmd.Process.Kill()
			return nil, 0, "cancelled", ""
		default:
		}
		if probeManagedRuntime(ctx, probeURL) {
			return done, 0, "", ""
		}
		time.Sleep(250 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	// Wait returns once the stderr copier has drained the pipe; a child still holding it gets 2 s.
	select {
	case <-done:
	case <-time.After(2 * time.Second):
	}
	return nil, http.StatusGatewayTimeout, "runtime_timeout",
		fmt.Sprintf("Timed out after %s waiting for the local runtime to become ready. ", aiRuntimeReadyTimeout) + stderrBuf.Summary()
}

type startAIRuntimeRequest struct {
	Provider string `json:"provider"`
	ModelID  string `json:"model_id"`
}

// detectHostRAMGB is a var so tests can exercise low-RAM llama-server flags deterministically.
var detectHostRAMGB = bundle.DetectHostRAMGB

func llamaServerArgs(modelPath, alias, port string, hostRAMGB float64, kvQuant bool) []string {
	ctxFlag, ctxVal := "--ctx-size", "16384"
	if hostRAMGB > 0 && hostRAMGB <= 16.5 {
		// Low-RAM hosts (<= 16 GB) cap context at 4096 with q8_0 KV cache to prevent OOM.
		ctxFlag, ctxVal = "-c", "4096"
	}
	args := []string{
		"--model", modelPath,
		"--alias", alias,
		"--host", "127.0.0.1",
		"--port", port,
		ctxFlag, ctxVal,
		"--flash-attn", "on",
		"--cache-prompt",
		"--parallel", "1",
		"--no-context-shift",
		"--offline",
		"--no-webui",
	}
	if kvQuant {
		args = append(args, "-ctk", "q8_0", "-ctv", "q8_0")
	}
	return args
}

func (rt *daemonRuntime) handleAIRuntimeStart(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Only owners or admins can start local AI runtimes."})
			return
		}
		if bundle.DirectMLXOnly() {
			rpcutil.WriteJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "direct_mlx_only", "message": "Select a trusted installed MLX model in the assistant. It starts on demand."})
			return
		}
		var req startAIRuntimeRequest
		if err := rpcutil.DecodeJSON(r, 8*1024, &req); err != nil {
			rpcutil.WriteError(w, err)
			return
		}
		if rt.mobileMode {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "mobile_no_local_runtime", "message": mobileNoLocalRuntimeMessage})
			return
		}
		modelID := strings.TrimSpace(req.ModelID)
		if !localIDRe.MatchString(modelID) {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_model_id", "message": "Invalid local model id."})
			return
		}
		// One start at a time: a second request would orphan the first llama-server and its RAM.
		if !rt.aiStartMu.TryLock() {
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "runtime_starting", "message": "Another local AI runtime is still starting. Wait for it to finish."})
			return
		}
		defer rt.aiStartMu.Unlock()
		// The model is reserved before it is looked up, so a delete cannot remove its files after the
		// working runtime is stopped for it, and a model being removed never stops the working runtime.
		key := strings.ToLower(modelID)
		rt.aiMu.Lock()
		if _, busy := rt.aiRemoving[key]; busy {
			rt.aiMu.Unlock()
			rpcutil.WriteJSON(w, http.StatusConflict, map[string]string{"error": "model_removing", "message": modelID + " is being removed."})
			return
		}
		rt.aiStarting = key
		rt.aiMu.Unlock()
		defer func() {
			rt.aiMu.Lock()
			rt.aiStarting = ""
			rt.aiMu.Unlock()
		}()
		installed, err := rt.listInstalledLocalModels()
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusInternalServerError, map[string]string{"error": "models_list_failed"})
			return
		}
		var chosen *installedLocalModel
		for i := range installed {
			if installed[i].ID == modelID {
				chosen = &installed[i]
				break
			}
		}
		if chosen == nil {
			rpcutil.WriteJSON(w, http.StatusNotFound, map[string]string{"error": "model_not_installed", "message": "Download the model from Hugging Face first."})
			return
		}
		provider := strings.ToLower(strings.TrimSpace(req.Provider))
		if provider == "" {
			provider = chosen.Provider
		}
		if provider != chosen.Provider {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "provider_mismatch", "message": fmt.Sprintf("Model %s requires provider %s.", chosen.ID, chosen.Provider)})
			return
		}
		if chosen.Role == "embedding" {
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "embedding_model_not_startable", "message": fmt.Sprintf("%s is an embedding model and cannot answer chat. Start a chat model instead.", chosen.ID)})
			return
		}
		var bin string
		var preferredPort int
		switch provider {
		case "llamacpp":
			bin = findLlamaServerBinary()
			preferredPort = 8080
			if bin == "" {
				rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "llamacpp_not_installed", "message": "llama-server binary not found on host (e.g. brew install llama.cpp)."})
				return
			}
		case "mlx":
			bin = rt.findMLXServerBinary()
			preferredPort = 8081
			if bin == "" {
				rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "mlx_not_installed", "message": "mlx_lm.server not found on Apple Silicon host (install mlx-lm on macOS arm64)."})
				return
			}
		default:
			rpcutil.WriteJSON(w, http.StatusBadRequest, map[string]string{"error": "unsupported_provider"})
			return
		}

		if rt.onRuntimeStarting != nil {
			rt.onRuntimeStarting(modelID)
		}
		// Stop the working runtime only once the replacement can launch. The port is reserved
		// after the stop so the old server's preferred port can be reused.
		rt.stopManagedAIRuntime()

		addr, err := reserveLoopbackPort(preferredPort)
		if err != nil {
			rpcutil.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "port_unavailable", "message": err.Error()})
			return
		}
		_, port, _ := net.SplitHostPort(addr)
		origin := "http://" + addr

		hostRAMGB := detectHostRAMGB(ctx)
		build := func(kvQuant bool) *exec.Cmd {
			if provider != "llamacpp" {
				c := exec.Command(bin, "--model", chosen.Path, "--host", "127.0.0.1", "--port", port)
				c.Env = append(os.Environ(), "HF_HUB_OFFLINE=1")
				return c
			}
			return exec.Command(bin, llamaServerArgs(chosen.Path, chosen.ID, port, hostRAMGB, kvQuant)...)
		}
		probeURL := origin + "/v1/models"
		if provider == "llamacpp" {
			probeURL = origin + "/health"
		}
		cmd := build(true)
		doneCh, status, code, detail := startManagedProcess(ctx, cmd, probeURL)
		if code == "runtime_exited" && provider == "llamacpp" && strings.Contains(detail, "cache type") {
			// A q8_0 KV cache needs an attention head size divisible by 32; use the f16 default.
			cmd = build(false)
			doneCh, status, code, detail = startManagedProcess(ctx, cmd, probeURL)
		}
		if code == "cancelled" {
			return
		}
		if code != "" {
			rpcutil.WriteJSON(w, status, map[string]string{"error": code, "message": strings.TrimSpace(detail)})
			return
		}

		rt.aiMu.Lock()
		rt.aiAutoDisabled = true
		rt.aiManaged = &managedAIRuntime{
			Provider: provider,
			ModelID:  chosen.ID,
			Origin:   origin,
			cmd:      cmd,
			done:     doneCh,
		}
		rt.aiMu.Unlock()

		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"provider": provider,
			"model_id": chosen.ID,
			"origin":   origin,
			"runtimes": rt.detectLocalRuntimes(ctx),
		})
	}
}

func (rt *daemonRuntime) handleAIRuntimeStop(nowFn func() time.Time) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpcutil.RequireMethod(w, r, http.MethodPost) {
			return
		}
		ctx, actor, ok := rpcutil.RequireActor(w, r, rt.actorResolver, nowFn(), "")
		if !ok {
			return
		}
		if actor.Role() != erpwire.Owner && actor.Role() != erpwire.Admin {
			rpcutil.WriteJSON(w, http.StatusForbidden, map[string]string{"error": "forbidden", "message": "Only owners or admins can stop local AI runtimes."})
			return
		}
		rt.aiStartMu.Lock()
		defer rt.aiStartMu.Unlock()
		rt.aiAutoDisabled = !bundle.DirectMLXOnly()
		rt.stopManagedAIRuntime()
		rpcutil.WriteJSON(w, http.StatusOK, map[string]any{
			"ok":       true,
			"runtimes": rt.detectLocalRuntimes(ctx),
		})
	}
}

// callLocalAITextWithTemp sends one chat completion to the loopback backend. Data factory callers go
// through callLocalAITextBudgeted, which screens the prompts first.
func (rt *daemonRuntime) callLocalAITextWithTemp(ctx context.Context, backend localAIBackend, model, systemPrompt, userPrompt string, maxTokens int, temperature float64) (string, error) {
	if strings.TrimSpace(model) == "" {
		return "", errors.New("no active local AI model")
	}
	if maxTokens <= 0 {
		maxTokens = 1400
	}
	messages := []map[string]string{
		{"role": "system", "content": systemPrompt},
		{"role": "user", "content": userPrompt},
	}
	client := pooledInferenceClient(rt.newAIHTTPClient(backend.Origin, 120*time.Second))

	if backend.Protocol == "openai" {
		payload := map[string]any{
			"model":       model,
			"stream":      false,
			"temperature": temperature,
			"max_tokens":  maxTokens,
			"messages":    messages,
		}
		if modelSupportsThinking(model) {
			payload["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
		}
		req, err := rt.chatRequest(ctx, backend.Origin, model, payload)
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		start := time.Now()
		res, err := client.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
		if err != nil {
			return "", err
		}
		if res.StatusCode != http.StatusOK {
			if rt.env.AIProvider == "omlx" {
				return "", fmt.Errorf("oMLX HTTP %d", res.StatusCode)
			}
			return "", fmt.Errorf("%s HTTP %d: %s", backend.Provider, res.StatusCode, strings.TrimSpace(string(raw)))
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Usage aiUsage `json:"usage"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", err
		}
		logAIRequest(ctx, "text", model, parsed.Usage, time.Since(start), time.Since(start))
		if len(parsed.Choices) == 0 || strings.TrimSpace(parsed.Choices[0].Message.Content) == "" {
			return "", errors.New("empty response from local OpenAI endpoint")
		}
		return strings.TrimSpace(parsed.Choices[0].Message.Content), nil
	}

	return "", fmt.Errorf("ai: %s backend is not OpenAI-compatible", backend.Provider)
}

// streamLocalAITextWithTemp streams one chat completion from the loopback OpenAI-compatible backend,
// stripping <think>...</think> blocks on the fly and delivering visible text deltas to onToken.
// If the stream is interrupted after visible tokens arrived, it returns the trimmed partial text
// alongside the error so callers can persist completed/partial answers safely.
func (rt *daemonRuntime) streamLocalAITextWithTemp(ctx context.Context, backend localAIBackend, model, systemPrompt, userPrompt string, maxTokens int, temperature float64, onToken func(string)) (string, error) {
	if strings.TrimSpace(model) == "" {
		return "", errors.New("no active local AI model")
	}
	if backend.Protocol != "openai" {
		return "", fmt.Errorf("ai: %s backend is not OpenAI-compatible", backend.Provider)
	}
	if maxTokens <= 0 {
		maxTokens = 1400
	}
	payload := map[string]any{
		"model":          model,
		"stream":         true,
		"temperature":    temperature,
		"max_tokens":     maxTokens,
		"stream_options": map[string]any{"include_usage": true},
		"messages": []map[string]string{
			{"role": "system", "content": systemPrompt},
			{"role": "user", "content": userPrompt},
		},
	}
	if modelSupportsThinking(model) {
		payload["chat_template_kwargs"] = map[string]any{"enable_thinking": false}
	}
	req, err := rt.chatRequest(ctx, backend.Origin, model, payload)
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	start := time.Now()
	res, err := rt.doModelStream(req, backend.Origin)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		if rt.env.AIProvider == "omlx" {
			return "", fmt.Errorf("oMLX HTTP %d", res.StatusCode)
		}
		raw, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return "", fmt.Errorf("%s HTTP %d: %s", backend.Provider, res.StatusCode, strings.TrimSpace(string(raw)))
	}
	// Fallback if the backend ignored stream=true and returned a single JSON payload.
	if !strings.Contains(strings.ToLower(res.Header.Get("Content-Type")), "text/event-stream") {
		raw, err := io.ReadAll(io.LimitReader(res.Body, 2<<20))
		if err != nil {
			return "", err
		}
		var parsed struct {
			Choices []struct {
				Message struct {
					Content string `json:"content"`
				} `json:"message"`
			} `json:"choices"`
			Usage aiUsage `json:"usage"`
		}
		if err := json.Unmarshal(raw, &parsed); err != nil {
			return "", err
		}
		logAIRequest(ctx, "text_stream", model, parsed.Usage, time.Since(start), time.Since(start))
		if len(parsed.Choices) == 0 {
			return "", errors.New("empty response from local OpenAI endpoint")
		}
		out := strings.TrimSpace(kbThinkBlock.ReplaceAllString(parsed.Choices[0].Message.Content, ""))
		if out == "" {
			return "", errors.New("empty response from local OpenAI endpoint")
		}
		if onToken != nil {
			onToken(out)
		}
		return out, nil
	}

	var (
		visible  strings.Builder
		stripper thinkTagStripper
		usage    aiUsage
		ttft     time.Duration
		finished bool
	)
	emitVisible := func(chunk string) {
		if chunk == "" {
			return
		}
		visible.WriteString(chunk)
		if onToken != nil && ctx.Err() == nil {
			onToken(chunk)
		}
	}
	scanner := bufio.NewScanner(res.Body)
	scanner.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		data, ok := strings.CutPrefix(line, "data:")
		if data = strings.TrimSpace(data); !ok || data == "" {
			continue
		}
		if data == "[DONE]" {
			finished = true
			break
		}
		var chunk struct {
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
			Choices []struct {
				Delta struct {
					Content          string `json:"content"`
					ReasoningContent string `json:"reasoning_content"`
					Reasoning        string `json:"reasoning"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *aiUsage `json:"usage"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil {
			continue
		}
		if chunk.Usage != nil {
			usage = *chunk.Usage
		}
		if chunk.Error != nil && chunk.Error.Message != "" {
			logAIRequest(ctx, "text_stream", model, usage, ttft, time.Since(start))
			return strings.TrimSpace(visible.String()), errors.New(chunk.Error.Message)
		}
		if len(chunk.Choices) > 0 {
			if fr := chunk.Choices[0].FinishReason; fr != nil && *fr != "" {
				finished = true
			}
			d := chunk.Choices[0].Delta
			if ttft == 0 && (d.Content != "" || d.ReasoningContent != "" || d.Reasoning != "") {
				ttft = time.Since(start)
			}
			if d.Content != "" {
				emitVisible(stripper.Write(d.Content))
			}
		}
	}
	scanErr := scanner.Err()
	if tail := stripper.Flush(); tail != "" {
		emitVisible(tail)
	}
	if ttft == 0 {
		ttft = time.Since(start)
	}
	logAIRequest(ctx, "text_stream", model, usage, ttft, time.Since(start))
	out := strings.TrimSpace(visible.String())
	if scanErr != nil {
		return out, scanErr
	}
	if !finished {
		if ctx.Err() != nil {
			return out, ctx.Err()
		}
		return "", errors.New("openai stream ended before [DONE]")
	}
	if out == "" {
		return "", errors.New("empty response from local OpenAI endpoint")
	}
	return out, nil
}

// mlxStagingName is the folder an MLX pull of id downloads into before it is renamed to mlx/<id>.
// The leading dot keeps it apart from every valid model ID, so x's staging is never model x.part.
// shortcut: staging folders named mlx/<id>.part by older builds are left alone, since one may be a
// real model; delete them by hand if a pull was interrupted before this change.
func mlxStagingName(id string) string { return "." + id + ".part" }

// Bound silence between reads, not the lifetime of a long generation.
type modelStreamBody struct {
	io.ReadCloser
	cancel  context.CancelFunc
	stall   *time.Timer
	timeout time.Duration
}

func (b *modelStreamBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		b.stall.Reset(b.timeout)
	}
	return n, err
}
func (b *modelStreamBody) Close() error {
	b.stall.Stop()
	b.cancel()
	return b.ReadCloser.Close()
}
func (rt *daemonRuntime) doModelStream(req *http.Request, origin string) (*http.Response, error) {
	ctx, cancel := context.WithCancel(req.Context())
	res, err := pooledInferenceClient(rt.newAIHTTPClient(origin, 0)).Do(req.WithContext(ctx))
	if err != nil {
		cancel()
		return nil, err
	}
	timeout := cmp.Or(rt.streamStallTimeout, 90*time.Second)
	res.Body = &modelStreamBody{res.Body, cancel, time.AfterFunc(timeout, cancel), timeout}
	return res, nil
}
