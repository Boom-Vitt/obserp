package datafactory

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRoleBackendSelection(t *testing.T) {
	gguf := LocalRoleBackend{Role: "chat", Backend: "llamacpp", Model: "qwen3.5:9b-q4_K_M", Source: "lmstudio"}
	mlx := LocalRoleBackend{Role: "chat", Backend: "mlx", Model: DefaultMLXChat}
	for _, tc := range []struct {
		reason, want string
		gguf         bool
	}{
		{"", "mlx", true},
		{"mlx_weights_missing", "llamacpp", true},
		{"mlx_lm_unusable", "llamacpp", true},
		{"mlx_weights_missing", "unavailable", false},
	} {
		var candidates []LocalRoleBackend
		if tc.gguf {
			candidates = append(candidates, gguf)
		}
		got := resolveRoleBackend("chat", mlx, tc.reason, candidates)
		if got.Backend != tc.want || (tc.reason != "" && got.Reason != tc.reason) || (got.Error != "") != (tc.want == "unavailable") {
			t.Fatalf("%+v: got %+v", tc, got)
		}
	}
}

func TestGGUFCacheCandidates(t *testing.T) {
	home := safeTempDir(t)
	t.Setenv("HF_HUB_CACHE", filepath.Join(home, "hub"))
	dir := filepath.Join(home, "hub", "models--local--Qwen3-Embedding-4B-GGUF", "snapshots", "a")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	dir2 := filepath.Join(home, ".lmstudio", "models", "local", "Qwen3.5-4B-GGUF")
	if err := os.MkdirAll(dir2, 0700); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 48)
	copy(header, "GGUF")
	binary.LittleEndian.PutUint32(header[4:], 3)
	binary.LittleEndian.PutUint64(header[8:], 1)
	for path, body := range map[string][]byte{
		filepath.Join(dir, "Qwen3-Embedding-4B-Q4_K_M.gguf"):  header,
		filepath.Join(dir2, "Qwen3.5-4B-Q4_K_M.gguf"):         header,
		filepath.Join(dir2, "mmproj-F16.gguf"):                header,
		filepath.Join(dir2, "Qwen3.5-4B-00001-of-00002.gguf"): header,
		filepath.Join(dir2, "Qwen3-ASR-1.7B.gguf"):            header,
		filepath.Join(dir2, "Qwen3.5-4B-broken.gguf"):         []byte("incomplete"),
	} {
		if err := os.WriteFile(path, body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	found := cachedGGUFs(context.Background(), home)
	for _, role := range []string{"embedding", "chat", "ocr"} {
		n := 0
		for _, m := range found {
			if m.Role == role {
				n++
				if m.Path == "" || (role == "ocr" && m.Projector == "") {
					t.Fatal(m)
				}
			}
		}
		if n != 1 {
			t.Fatalf("%s found %d: %+v", role, n, found)
		}
	}
}

// Without MLX, the plan uses only GGUF weights a local llama-server can load.
func TestAdvisorResolvesOnlyInstalledGGUFModalities(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "1")
	home := safeTempDir(t)
	t.Setenv("HOME", home)
	t.Setenv("HF_HUB_CACHE", filepath.Join(home, "hub"))
	server := filepath.Join(safeTempDir(t), "llama-server")
	if err := os.WriteFile(server, []byte("#!/bin/sh\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERP_LLAMA_SERVER", server)
	dir := filepath.Join(home, ".lmstudio", "models", "local", "Qwen3.5-4B-GGUF")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	header := make([]byte, 48)
	copy(header, "GGUF")
	binary.LittleEndian.PutUint32(header[4:], 3)
	binary.LittleEndian.PutUint64(header[8:], 1)
	for _, name := range []string{"Qwen3.5-4B-Q4_K_M.gguf", "mmproj-F16.gguf", "Qwen3-Embedding-4B-Q4_K_M.gguf"} {
		if err := os.WriteFile(filepath.Join(dir, name), header, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	ev := DiskEvidence{StoreDir: safeTempDir(t), Hardware: HardwareSummary{OS: "darwin", Arch: "arm64", RAMGB: 48}}
	got := FetchResearchTrends(t.Context(), ev, AdvisorOptions{}).LocalRolePlan
	want := map[string]string{"chat": "Qwen3.5-4B-Q4_K_M.gguf", "embedding": "Qwen3-Embedding-4B-Q4_K_M.gguf", "ocr": "Qwen3.5-4B-Q4_K_M.gguf", "vision": "", "asr": "", "rerank": ""}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for _, m := range got {
		if m.Model != want[m.Role] || m.Reason != "mlx_runtime_unavailable" || (m.Error != "") != (m.Role == "asr" || m.Role == "rerank" || m.Role == "vision") {
			t.Fatal(m)
		}
	}
}

// Opt-in because this checks the real trusted venv, weights and loopback registry.
func TestLive48GBRolePlan(t *testing.T) {
	if os.Getenv("OBSERP_LIVE_ROLE_PLAN") != "1" {
		t.Skip("live Mac role discovery")
	}
	plan := NewStore("").ResolveLocalRolePlan(t.Context(), HardwareSummary{OS: "darwin", Arch: "arm64", RAMGB: 48})
	for _, m := range plan {
		t.Logf("%s %s %s %s %s %s", m.Role, m.Backend, m.Model, m.Source, m.Reason, m.Error)
	}
	if len(plan) != 5 {
		t.Fatal(plan)
	}
}

// Thai dictation follows the catalog or an explicit choice, skipping a model that is
// not installed, not trusted, or does not load (the stub interpreter fails loads named by failLoad).
// 64 GB: from 48 GB the chat model leaves no room for the 4 GB Qwen3-ASR beside the smaller ASR budget.
func TestASRPriority(t *testing.T) {
	const openThai = "iapp/OpenThai2.1-ASR-Edge-20261205-MLX"
	const pathumma, qwen = "nectec/Pathumma-stt-th-fastconformer-rnnt-large", "mlx-community/Qwen3-ASR-1.7B-bf16"
	for _, tc := range []struct {
		name                                      string
		openthai, trustOpenThai                   bool
		pathumma, qwen, verify                    bool
		failLoad, want, wantReasonEmpty, override string
	}{
		{"Paxa missing", true, true, true, true, false, "", pathumma, "", ""},
		{"Paxa missing with probe", true, true, true, true, true, "", pathumma, "", ""},
		{"pathumma fails to load", true, true, true, true, true, "*Pathumma*", openThai, "", ""},
		{"override", true, true, true, true, false, "", openThai, "", openThai},
		{"untrusted override", true, false, true, true, false, "", pathumma, "", openThai},
		{"invalid override", true, true, true, true, false, "", pathumma, "", "/tmp/" + openThai},
		{"openthai and pathumma fail to load", true, true, true, true, true, "*ASR-Edge*|*Pathumma*", qwen, "", ""},
		{"openthai missing", false, false, true, true, false, "", pathumma, "", ""},
		{"openthai untrusted", true, false, true, true, false, "", pathumma, "", ""},
		{"only qwen", false, false, false, true, false, "", qwen, "", ""},
		{"none installed", false, false, false, false, false, "", "", "mlx_weights_missing", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := makePrivateTestDir(t)
			store := NewStore(filepath.Join(tmp, "df"))
			defer func() { _ = store.Close() }()
			site := filepath.Join(tmp, "site")
			interp := filepath.Join(tmp, "python")
			stub := "#!/bin/sh\nexit 0\n"
			if tc.failLoad != "" {
				stub = "#!/bin/sh\ncase \"${8##*/}\" in " + tc.failLoad + ") exit 1;; esac\nexit 0\n"
			}
			for path, data := range map[string]string{
				filepath.Join(site, "mlx_audio", "__init__.py"): "",
				interp: stub,
			} {
				if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(data), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			install := func(repo string, trust bool) {
				dir := filepath.Join(store.Root, "mlx-models", strings.ReplaceAll(repo, "/", "--"))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"parakeet"}`), 0o600)
				_ = os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("weights"), 0o600)
				if trust {
					if _, err := store.TrustMLXModelDir(dir); err != nil {
						t.Fatal(err)
					}
				}
			}
			if tc.openthai {
				install(openThai, tc.trustOpenThai)
			}
			if tc.pathumma {
				install(pathumma, true)
			}
			if tc.qwen {
				install(qwen, true)
			}
			trusted, _ := readPrivatePolicyLines(store, store.TrustedMLXModelsFile())
			rt := verifiedMLXRuntime{RealExecutable: interp, SitePackages: site}
			t.Setenv("OBSERP_ASR_MODEL", tc.override)
			got, reason := store.usableMLX(t.Context(), makePrivateTestDir(t), "asr", MLXTierPlan(64), rt, trusted, tc.verify)
			if got.Model != tc.want || reason != tc.wantReasonEmpty {
				t.Fatalf("model %q reason %q, want %q %q", got.Model, reason, tc.want, tc.wantReasonEmpty)
			}
		})
	}
}

// Receipts fall back to the chat vision tower when the dedicated parser is off or missing.
func TestOCRPrefersOpenThaiParser(t *testing.T) {
	for _, tc := range []struct {
		name, env    string
		parser       bool
		want, vision string
	}{
		{"parser installed", "", true, DefaultMLXOCR, DefaultMLXChat},
		{"parser turned off", "off", true, DefaultMLXChat, DefaultMLXChat},
		{"parser missing", "", false, DefaultMLXChat, DefaultMLXChat},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("OBSERP_AI_OCR_PARSER", tc.env)
			tmp := makePrivateTestDir(t)
			store := NewStore(filepath.Join(tmp, "df"))
			defer func() { _ = store.Close() }()
			site := filepath.Join(tmp, "site")
			if err := os.MkdirAll(filepath.Join(site, "mlx_vlm"), 0o700); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(site, "mlx_vlm", "__init__.py"), nil, 0o600)
			install := func(repo, cfg string) {
				dir := filepath.Join(store.Root, "mlx-models", strings.ReplaceAll(repo, "/", "--"))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600)
				_ = os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("weights"), 0o600)
				if _, err := store.TrustMLXModelDir(dir); err != nil {
					t.Fatal(err)
				}
			}
			install(DefaultMLXChat, `{"model_type":"qwen3_5","vision_config":{"depth":1}}`)
			if tc.parser {
				install(DefaultMLXOCR, `{"model_type":"nemotron_parse","architectures":["RadioMBartPrefixForCausalLM"]}`)
			}
			trusted, _ := readPrivatePolicyLines(store, store.TrustedMLXModelsFile())
			rt := verifiedMLXRuntime{RealExecutable: filepath.Join(tmp, "python"), SitePackages: site}
			got, reason := store.usableMLX(t.Context(), makePrivateTestDir(t), "ocr", MLXTierPlan(48), rt, trusted, false)
			if got.Model != tc.want || reason != "" {
				t.Fatalf("model %q reason %q, want %q", got.Model, reason, tc.want)
			}
			got, reason = store.usableMLX(t.Context(), makePrivateTestDir(t), "vision", MLXTierPlan(48), rt, trusted, false)
			if got.Model != tc.vision || got.Source != "mlx_vlm" || reason != "" {
				t.Fatalf("vision model %q reason %q, want %q", got.Model, reason, tc.vision)
			}
		})
	}
}

// When OpenThai is preferred explicitly, a runtime without qwen4_exp falls back to Qwen3.5.
func TestChatFallsBackWhenRuntimeLacksQwen4(t *testing.T) {
	const heavy = "iapp/OpenThai2.2-Qwen4-35b-a3b-MLX-4bit"
	tier := []MLXCatalogModel{{Repo: heavy, Role: "chat"}, {Repo: DefaultMLXChat, Role: "chat"}}
	for _, tc := range []struct {
		name   string
		qwen4  bool
		pkg    bool // newer mlx_lm ships models/<type>/__init__.py instead of models/<type>.py
		want   string
		reason bool
	}{
		{"runtime has qwen4_exp", true, false, heavy, false},
		{"runtime has qwen4_exp as a package", true, true, heavy, false},
		{"runtime lacks qwen4_exp", false, false, DefaultMLXChat, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tmp := makePrivateTestDir(t)
			store := NewStore(filepath.Join(tmp, "df"))
			defer func() { _ = store.Close() }()
			site := filepath.Join(tmp, "site")
			models := filepath.Join(site, "mlx_lm", "models")
			if err := os.MkdirAll(models, 0o700); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(site, "mlx_lm", "__init__.py"), nil, 0o600)
			_ = os.WriteFile(filepath.Join(site, "mlx_lm", "utils.py"), []byte(`MODEL_REMAPPING = {"mistral": "llama"}`), 0o600)
			_ = os.WriteFile(filepath.Join(models, "qwen3_5.py"), nil, 0o600)
			if tc.qwen4 && tc.pkg {
				_ = os.MkdirAll(filepath.Join(models, "qwen4_exp"), 0o700)
				_ = os.WriteFile(filepath.Join(models, "qwen4_exp", "__init__.py"), nil, 0o600)
			} else if tc.qwen4 {
				_ = os.WriteFile(filepath.Join(models, "qwen4_exp.py"), nil, 0o600)
			}
			for repo, mt := range map[string]string{heavy: "qwen4_exp", DefaultMLXChat: "qwen3_5"} {
				dir := filepath.Join(store.Root, "mlx-models", strings.ReplaceAll(repo, "/", "--"))
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"model_type":"`+mt+`"}`), 0o600)
				_ = os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("weights"), 0o600)
				if _, err := store.TrustMLXModelDir(dir); err != nil {
					t.Fatal(err)
				}
			}
			trusted, _ := readPrivatePolicyLines(store, store.TrustedMLXModelsFile())
			rt := verifiedMLXRuntime{RealExecutable: "python", SitePackages: site}
			got, why := store.usableMLX(t.Context(), makePrivateTestDir(t), "chat", tier, rt, trusted, false)
			if why != "" || got.Model != tc.want || strings.Contains(got.Reason, "qwen4_exp") != tc.reason {
				t.Fatalf("model %q reason %q (%q), want %q fallback reason %v", got.Model, got.Reason, why, tc.want, tc.reason)
			}
		})
	}
}

func TestASRPaxaWeightsOnlyAndCatalogOverrides(t *testing.T) {
	const paxa = "paxalabs/paxa-poopeyasr-50m-4bit-mlx"
	root := makePrivateTestDir(t)
	store := NewStore(root)
	defer store.Close()
	site := filepath.Join(root, "site")
	installPackage := func(name string) {
		t.Helper()
		pkg := filepath.Join(site, name)
		if err := os.MkdirAll(pkg, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(pkg, "__init__.py"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	installPackage("mlx/nn")
	rt := verifiedMLXRuntime{RealExecutable: "/usr/bin/false", SitePackages: site}
	var trusted []string
	install := func(repo, cfg string) {
		t.Helper()
		dir := filepath.Join(root, "mlx-models", strings.ReplaceAll(repo, "/", "--"))
		makeInertModelDir(t, dir, cfg, "", "")
		if _, err := store.TrustMLXModelDir(dir); err != nil {
			t.Fatal(err)
		}
		trusted = append(trusted, dir)
	}
	install(paxa, `{"chars":["a"],"cut":{"hidden":[1024,512]},"df":384,"db":512,"dc":256}`)
	check := func(override, want string) {
		t.Helper()
		t.Setenv("OBSERP_ASR_MODEL", override)
		got, why := store.usableMLX(t.Context(), root, "asr", MLXTierPlan(48), rt, trusted, false)
		if got.Model != want || why != "" {
			t.Fatalf("override %q chose %q (%s), want %q", override, got.Model, why, want)
		}
	}
	t.Setenv("OBSERP_ASR_MODEL", "")
	if got, _ := store.usableMLX(t.Context(), root, "asr", MLXTierPlan(48), rt, trusted, false); got.Model != "" {
		t.Fatal("Paxa selected without numpy")
	}
	installPackage("numpy")
	check("", paxa) // No mlx_audio and no checkpoint Python files.
	installPackage("mlx_audio")
	for _, m := range AppleSiliconMLXCatalog {
		if m.Role == "asr" && m.Repo != paxa {
			install(m.Repo, "{}")
		}
	}
	for _, m := range AppleSiliconMLXCatalog {
		if m.Role == "asr" {
			check(m.Repo, m.Repo)
		}
	}
	check("", paxa)
	check(DefaultMLXChat, paxa)
	check(trusted[1], paxa)
}
