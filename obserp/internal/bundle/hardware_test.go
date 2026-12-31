package bundle

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectMLXHardwareModelDirectory(t *testing.T) {
	previous := directMLXOnly.Load()
	directMLXOnly.Store(true)
	t.Cleanup(func() { directMLXOnly.Store(previous) })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OBSERP_DATA", "")
	t.Setenv("OBSERP_PROD_DATA", "")
	t.Setenv("OBSERP_DEV_DATA", "")
	legacy := filepath.Join(home, ".data-factory")
	dedicated := filepath.Join(home, ".local", "share", "obserp", "data-factory")
	custom := filepath.Join(home, "custom-data-factory")
	for _, dir := range []string{legacy, custom} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	const foreign = "foreign store sentinel"
	sentinel := filepath.Join(legacy, "graph_vector.db")
	if err := os.WriteFile(sentinel, []byte(foreign), 0o600); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		name, override, want, protectedDir string
		createDedicated                    bool
	}{
		{name: "fresh default with foreign legacy", want: dedicated},
		{name: "custom operator path", override: custom, want: custom},
		{name: "explicit legacy operator path", override: legacy, want: legacy},
		{name: "missing operator path", override: filepath.Join(home, "missing")},
		{name: "protected operator path", override: custom, protectedDir: custom},
		{name: "existing dedicated default", want: dedicated, createDedicated: true},
		{name: "explicit dedicated path", override: dedicated, want: dedicated, createDedicated: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("DATA_FACTORY_HOME", tc.override)
			t.Setenv("OBSERP_DEV_DATA", tc.protectedDir)
			if tc.createDedicated {
				if err := os.MkdirAll(dedicated, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if got := modelDirectory(); got != tc.want {
				t.Errorf("model directory = %q, want %q", got, tc.want)
			}
			if tc.want == "" {
				if got := DetectHardware(t.Context()).DiskGB; got != 0 {
					t.Errorf("disk GB for refused standalone override = %v, want 0", got)
				}
			}
			if !tc.createDedicated {
				if _, err := os.Lstat(dedicated); !os.IsNotExist(err) {
					t.Fatalf("lookup should leave the dedicated directory absent, got %v", err)
				}
			}
		})
	}
	if got, err := os.ReadFile(sentinel); err != nil || string(got) != foreign {
		t.Fatalf("foreign store sentinel changed: %q, %v", got, err)
	}
}

func TestDetectHardwareAtSkipsUnavailableDirectory(t *testing.T) {
	previous := directMLXOnly.Swap(true)
	t.Cleanup(func() { directMLXOnly.Store(previous) })

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("OBSERP_DATA", "")
	t.Setenv("OBSERP_PROD_DATA", "")
	t.Setenv("OBSERP_DEV_DATA", "")
	foreign := filepath.Join(home, "foreign-store")
	if err := os.Mkdir(foreign, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATA_FACTORY_HOME", foreign)
	if got := modelDirectory(); got != foreign {
		t.Fatalf("standalone disk directory = %q, want %q", got, foreign)
	}

	for _, dir := range []string{"", filepath.Join(home, "missing-selected-store")} {
		if got := DetectHardwareAt(t.Context(), dir).DiskGB; got != 0 {
			t.Errorf("disk GB for %q = %v, want 0", dir, got)
		}
	}
}

func TestHardwareFitProfiles(t *testing.T) {
	for _, test := range []struct {
		name, os, arch    string
		ram, vram, budget float64
		fits              bool
	}{
		{"apple8", "darwin", "arm64", 8, 0, 2, false}, {"cpu8", "windows", "amd64", 8, 0, 4.8, true},
		{"apple16", "darwin", "arm64", 16, 0, 8, true}, {"apple24", "darwin", "arm64", 24, 0, 14, true},
		{"apple32", "darwin", "arm64", 32, 0, 20, true}, {"apple48", "darwin", "arm64", 48, 0, 32, true},
		{"apple64", "darwin", "arm64", 64, 0, 44, true}, {"nvidia8", "linux", "amd64", 32, 8, 7.2, true},
		{"nvidia12", "linux", "amd64", 32, 12, 10.8, true}, {"nvidia24", "windows", "amd64", 32, 24, 21.6, true},
		{"cpu16", "linux", "amd64", 16, 0, 9.6, true}, {"unknown", "darwin", "arm64", 0, 0, 0, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			h := Hardware{OS: test.os, Arch: test.arch, RAMGB: test.ram, VRAMGB: test.vram, DiskGB: 100}
			f := FitModel(OCRModel, h)
			if math.Abs(f.BudgetGB-test.budget) > 0.001 || (f.State == "fits" || f.State == "tight") != test.fits {
				t.Fatalf("got %+v", f)
			}
			recRoles := map[string]bool{}
			for id, fit := range HardwareFits(h).Fits {
				if fit.Recommended {
					if fit.RequiredGB > fit.BudgetGB || CheckModelFit(id, h) != nil {
						t.Fatalf("unsafe recommendation %s %+v", id, fit)
					}
					if m, ok := findModel(id); ok {
						recRoles[m.Role] = true
					}
				}
			}
			if test.budget > 0 && (!recRoles["text"] || !recRoles["ocr"]) {
				t.Fatalf("expected selectable text and ocr recommendations for %s, got roles %+v", test.name, recRoles)
			}
		})
	}
}
func TestFitBoundaryDiskUnknownAndTier(t *testing.T) {
	h := Hardware{OS: "darwin", Arch: "arm64", RAMGB: 12, DiskGB: 100}
	if f := FitModel(OCRModel, h); f.State != "tight" || !HardwareFits(h).Fits[OCRModel].Recommended {
		t.Fatalf("%+v", f)
	}
	if f := FitModel(LocalModel, h); f.State != "too-large" || f.Reason != "memory" {
		t.Fatalf("%+v", f)
	}
	h.RAMGB = 16
	if f := FitModel(LocalModel, h); f.State != "fits" {
		t.Fatalf("16GB mac should fit %s: %+v", LocalModel, f)
	}
	if f := FitModel(LocalModel, Hardware{OS: "windows", Arch: "amd64", RAMGB: 16, VRAMGB: 8, DiskGB: 100}); f.State != "tight" {
		t.Fatalf("RTX 8GB should be tight for %s: %+v", LocalModel, f)
	}
	h.RAMGB = 12
	h.DiskGB = 1
	if f := FitModel(OCRModel, h); f.Reason != "disk" {
		t.Fatalf("%+v", f)
	}
	h.DiskGB = 0
	if f := FitModel(OCRModel, h); f.State != "unknown" || CheckModelFit(OCRModel, h) == nil {
		t.Fatalf("%+v", f)
	}
	for _, ram := range []int{0, 8, 16, 24, 32, 64} {
		if got := MemoryTier(float64(ram)); got != ram {
			t.Fatalf("tier %d: %d", ram, got)
		}
	}
	if MemoryTier(23) != 24 || MemoryTier(48) != 32 {
		t.Fatalf("boundary tiers: 23->%d, 48->%d", MemoryTier(23), MemoryTier(48))
	}
}
func TestHardwareParsersAndCatalog(t *testing.T) {
	total, available := parseMeminfo("MemTotal: 16777216 kB\nMemAvailable: 8388608 kB\nmalformed")
	if total != 16 || available != 8 || largestVRAM("8192\n24576\nnot supported") != 24 {
		t.Fatal("hardware parsing")
	}
	var catalog struct {
		Version int            `json:"version"`
		Models  []catalogModel `json:"models"`
	}
	if err := json.Unmarshal(ModelCatalogJSON(), &catalog); err != nil || catalog.Version != 2 {
		t.Fatal("catalog version/JSON", err)
	}
	seen := map[string]bool{}
	for _, m := range catalog.Models {
		if !safeModelID(m.ID) || seen[m.ID] || m.EstRuntimeMemGB <= 0 || m.FileSizeBytes <= 0 || m.Role == "" {
			t.Fatalf("invalid entry %+v", m)
		}
		seen[m.ID] = true
	}
	for _, tc := range []struct {
		id        string
		h         Hardware
		fits      bool
		wantTight bool
	}{
		{"gemma4:e2b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 8, DiskGB: 100}, true, true},
		{"suraponocr/typhoon-ocr2-0.8b:latest", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 8, DiskGB: 100}, true, true},
		{"qwen3.5:4b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 8, DiskGB: 100}, false, false},
		{"gemma4:e2b", Hardware{OS: "windows", Arch: "amd64", RAMGB: 8, DiskGB: 100}, true, false},
		{"qwen3.5:4b", Hardware{OS: "windows", Arch: "amd64", RAMGB: 8, DiskGB: 100}, true, true},
		{"hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m", Hardware{OS: "windows", Arch: "amd64", RAMGB: 8, DiskGB: 100}, true, false},
		{"scb10x/typhoon-ocr-3b", Hardware{OS: "windows", Arch: "amd64", RAMGB: 8, DiskGB: 100}, true, true},
		{"mimo-v2.6", Hardware{OS: "windows", Arch: "amd64", RAMGB: 16, VRAMGB: 8, DiskGB: 100}, true, true},
		{"qwen3.5:9b-q4_k_m", Hardware{OS: "windows", Arch: "amd64", RAMGB: 16, VRAMGB: 8, DiskGB: 100}, true, true},
		{"gemma4:e4b", Hardware{OS: "windows", Arch: "amd64", RAMGB: 16, VRAMGB: 8, DiskGB: 100}, true, false},
		{"mimo-v2.6", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 16, DiskGB: 100}, true, false},
		{"qwen3.5:9b-q4_k_m", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 16, DiskGB: 100}, true, false},
		{"gemma4:e4b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 16, DiskGB: 100}, true, false},
		{"gemma4:12b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 24, DiskGB: 100}, true, false},
		{"x/flux2-klein:4b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 24, DiskGB: 100}, true, false},
		{"gpt-oss:20b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 24, DiskGB: 100}, true, true},
		{"gemma4:26b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 32, DiskGB: 100}, true, true},
		{"devstral-small-2", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 32, DiskGB: 100}, true, true},
		{"qwen3.6:27b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 48, DiskGB: 100}, true, false},
		{"qwen3.8:27b", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 48, DiskGB: 100}, true, false},
	} {
		f := FitModel(tc.id, tc.h)
		fits := f.State == "fits" || f.State == "tight"
		if fits != tc.fits || (tc.fits && (f.State == "tight") != tc.wantTight) {
			t.Fatalf("tier fit mismatch for %s on %+v: %+v", tc.id, tc.h, f)
		}
	}
}

func TestCatalogRejectsInvalidData(t *testing.T) {
	for _, data := range []string{`not json`, `{"version":2,"models":[]}`, `{"version":3,"models":[{"id":"qwen3.5:4b","role":"ocr","fileSizeBytes":1,"platforms":["linux"],"arches":["any"]}]}`, `{"version":1,"models":[{"id":"../bad"}]}`} {
		if _, err := parseCatalog([]byte(data)); err == nil {
			t.Fatalf("accepted %s", data)
		}
	}
	catalog := loadCatalog()
	catalog.Models = append(catalog.Models, catalog.Models[0])
	data, _ := json.Marshal(catalog)
	if _, err := parseCatalog(data); err == nil {
		t.Fatal("duplicate model accepted")
	}
}

func TestUnestimatedContextCannotEnableOptionalDownload(t *testing.T) {
	h := Hardware{OS: "darwin", Arch: "arm64", RAMGB: 64, DiskGB: 100}
	report := HardwareFits(h)
	for _, m := range loadCatalog().Models {
		if m.OptIn && report.Fits[m.ID].Recommended {
			t.Fatalf("opt-in model %s must never be auto-recommended", m.ID)
		}
	}
	// Missing host capacity keeps downloads blocked with "unknown" regardless of catalog opt-in estimates.
	if f := FitModel("hf.co/mradermacher/typhoon-ocr2-2b-gguf:q4_k_m", Hardware{OS: "darwin", Arch: "arm64", RAMGB: 0, DiskGB: 100}); f.State != "unknown" {
		t.Fatalf("expected unknown fit when RAM is unmeasured, got %+v", f)
	}
	if f := FitModel("missing-catalog-entry", h); f.State != "unknown" || CheckModelFit("missing-catalog-entry", h) == nil {
		t.Fatalf("unestimated/unknown model enabled download: %+v", f)
	}
}

func TestDetectRuntimesNamesOnlyAnsweringLoopbackServers(t *testing.T) {
	serve := func(path, body string) *httptest.Server {
		return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet || r.URL.Path != path {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(body))
		}))
	}
	props := serve("/props", `{"default_generation_settings":{}}`)
	wrong := serve("/v1/models", `<html>another local app</html>`)
	closed := serve("/", "")
	closed.Close()
	defer props.Close()
	defer wrong.Close()
	hosts := map[int]string{8080: props.URL, 1234: wrong.URL}
	got := detectRuntimes(context.Background(), func(port int) string {
		if url, ok := hosts[port]; ok {
			return strings.TrimPrefix(url, "http://")
		}
		return strings.TrimPrefix(closed.URL, "http://")
	})
	if len(got) != 1 || got[0] != "llama.cpp server" {
		t.Fatalf("got %v", got)
	}
	none := detectRuntimes(context.Background(), func(int) string { return strings.TrimPrefix(closed.URL, "http://") })
	if none == nil || len(none) != 0 {
		t.Fatalf("got %v", none)
	}
}

func TestMeasuredRunsAreValidatedAndMatchedToThisChip(t *testing.T) {
	catalog := loadCatalog()
	model := catalog.Models[0]
	run := MeasuredRun{OS: "darwin", Chip: "Fixture chip", Runtime: "fixture-runtime/1", Context: model.Context, Quant: model.Quant, PeakMemoryGB: 8.5, TokensPerSec: 12.3, Date: "2026-11-12"}
	older := run
	older.Date, older.PeakMemoryGB = "2026-10-01", 9
	model.MeasuredRuns = []MeasuredRun{older, run}
	if got := measuredFor(model, Hardware{OS: "darwin", Chip: " fixture CHIP "}); got == nil || got.PeakMemoryGB != 8.5 {
		t.Fatalf("newest matching run, got %+v", got)
	}
	for _, h := range []Hardware{{OS: "linux", Chip: "Fixture chip"}, {OS: "darwin", Chip: "Other chip"}, {OS: "darwin"}} {
		if measuredFor(model, h) != nil {
			t.Fatalf("matched %+v", h)
		}
	}
	for id, fit := range HardwareFits(Hardware{OS: "darwin", Arch: "arm64", Chip: "Fixture chip", RAMGB: 64, DiskGB: 100}).Fits {
		if fit.Measured != nil {
			t.Fatalf("shipped catalog has no lab runs for Fixture chip, got one for %s", id)
		}
	}
	m5Fits := HardwareFits(Hardware{OS: "darwin", Arch: "arm64", Chip: "Apple M5 Max", RAMGB: 48, DiskGB: 100}).Fits
	for _, id := range []string{"qwen3.5:9b-q4_k_m", "qwen3.5:4b", "suraponocr/typhoon-ocr2-0.8b:latest"} {
		if m5Fits[id].Measured == nil {
			t.Fatalf("expected measured run for Apple M5 Max on %s", id)
		}
	}
	for name, edit := range map[string]func(*MeasuredRun){
		"quant": func(r *MeasuredRun) { r.Quant = "other" }, "context": func(r *MeasuredRun) { r.Context++ },
		"date": func(r *MeasuredRun) { r.Date = "12/11/2026" }, "peak": func(r *MeasuredRun) { r.PeakMemoryGB = 0 },
		"speed": func(r *MeasuredRun) { r.TokensPerSec = -1 }, "chip": func(r *MeasuredRun) { r.Chip = " " },
		"runtime": func(r *MeasuredRun) { r.Runtime = "" }, "os": func(r *MeasuredRun) { r.OS = "" },
	} {
		bad := run
		edit(&bad)
		catalog.Models[0].MeasuredRuns = []MeasuredRun{bad}
		data, _ := json.Marshal(catalog)
		if _, err := parseCatalog(data); err == nil {
			t.Fatalf("accepted bad %s", name)
		}
	}
	catalog.Models[0].MeasuredRuns = []MeasuredRun{run}
	data, _ := json.Marshal(catalog)
	if _, err := parseCatalog(data); err != nil {
		t.Fatal(err)
	}
}
