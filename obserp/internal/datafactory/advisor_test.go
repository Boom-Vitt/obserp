package datafactory

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestScanDiskEvidenceFetchTrendsAndBuildProposals(t *testing.T) {
	t.Setenv("OBSERP_LOCAL_MODELS", "0") // Exercise research without consulting the developer's installed models.
	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "store")
	home := filepath.Join(tmp, "home")
	store := NewStore(storeDir)

	// Populate redacted sessions (Claude Code + Codex + obserp)
	ts1 := "2026-11-01T10:00:00Z"
	ts2 := "2026-11-21T10:00:00Z"
	mSonnet := "claude-sonnet-4-5"
	mCodex := "gpt-5-codex"
	projKeep := filepath.Join(home, "orca", "projects", "obserp")
	projSecret := filepath.Join(home, "client-secret")

	_, err := store.Save("claude-code", "s1", []ParsedMessage{
		{Role: "user", Text: "fix go test error in sql ledger VAT calculation and refactor api endpoint cleanly", TS: &ts1, Model: &mSonnet, CWD: &projKeep},
		{Role: "assistant", Text: "Fixed VAT integer satang SQL function.", TS: &ts1, Model: &mSonnet, CWD: &projKeep},
		{Role: "user", Text: "ช่วยสรุปรายงาน VAT 7% ประจำเดือนสำหรับร้านกาแฟในระบบ obserp ให้หน่อยครับ", TS: &ts2, Model: &mSonnet, CWD: &projKeep},
		{Role: "assistant", Text: "สรุปยอดภาษีมูลค่าเพิ่ม 7% เรียบร้อยครับ", TS: &ts2, Model: &mSonnet, CWD: &projKeep},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.Save("codex", "r1", []ParsedMessage{
		{Role: "user", Text: "done?", TS: &ts2, Model: &mCodex, CWD: &projKeep},
		{Role: "assistant", Text: "Yes.", TS: &ts2, Model: &mCodex, CWD: &projKeep},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Create workspace disk assets + an excluded secret directory + node_modules to verify skips.
	_ = os.MkdirAll(filepath.Join(home, "thai-ocr-train", "images"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "thai-ocr-train", "train.jsonl"), []byte(`{"image":"images/a.jpg","text":"ก"}`+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(home, "thai-ocr-train", "images", "a.jpg"), []byte("jpg"), 0o600)

	_ = os.MkdirAll(filepath.Join(home, "claude-trading", "node_modules", "pkg"), 0o755)
	_ = os.WriteFile(filepath.Join(home, "claude-trading", "signals.csv"), []byte("ts,price\n1,100\n"), 0o600)
	_ = os.WriteFile(filepath.Join(home, "claude-trading", "strategy.py"), []byte("print('ok')\n"), 0o600)
	_ = os.WriteFile(filepath.Join(home, "claude-trading", "node_modules", "pkg", "ignored.js"), []byte("x"), 0o600)

	_ = os.MkdirAll(projSecret, 0o755)
	_ = os.WriteFile(filepath.Join(projSecret, "private.csv"), []byte("secret"), 0o600)
	if _, err := store.Exclude(projSecret, false); err != nil {
		t.Fatal(err)
	}

	hw := HardwareSummary{OS: "darwin", Arch: "arm64", Chip: "Apple M5 Max", RAMGB: 48, DiskGB: 100, Runtimes: []string{"llama.cpp server"}}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	ev, err := store.ScanDiskEvidence(ctx, AdvisorOptions{
		HomeDir:  home,
		Hardware: hw,
	})
	if err != nil {
		t.Fatalf("ScanDiskEvidence: %v", err)
	}
	if ev.TotalSessions != 2 || ev.TotalMessages != 6 || ev.ActiveDays < 20 {
		t.Fatalf("unexpected evidence totals: %+v", ev)
	}
	if ev.EstTotalCloudCostUSD <= 0 || ev.Disk.DatasetFiles != 2 || ev.Disk.ImageFiles != 1 {
		t.Fatalf("unexpected cost or disk counts: cost=%.4f disk=%+v", ev.EstTotalCloudCostUSD, ev.Disk)
	}
	for _, f := range ev.Disk.TopFolders {
		if strings.Contains(f.Path, "client-secret") {
			t.Fatalf("excluded folder leaked into disk scan: %+v", f)
		}
	}

	// Mock arXiv + Hugging Face endpoints and verify strictly generic queries.
	var capturedQueries []string
	arxivSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedQueries = append(capturedQueries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/atom+xml")
		_, _ = w.Write([]byte(`<?xml version="1.0" encoding="UTF-8"?>
<feed xmlns="http://www.w3.org/2005/Atom">
  <entry>
    <id>http://arxiv.org/abs/2611.01234v1</id>
    <published>2026-11-20T00:00:00Z</published>
    <title>Cost-Optimal Local LLM Routing</title>
    <summary>Routes routine prompts to local 4B models.</summary>
    <author><name>Jane Doe</name></author>
  </entry>
</feed>`))
	}))
	defer arxivSrv.Close()

	hfSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedQueries = append(capturedQueries, r.URL.RawQuery)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`[{"id":"mlx-community/Qwen3-8B-4bit","downloads":12000,"likes":95,"pipeline_tag":"text-generation","tags":["mlx","qwen3"]}]`))
	}))
	defer hfSrv.Close()

	trends := FetchResearchTrends(ctx, ev, AdvisorOptions{
		IncludeInternet: true,
		Hardware:        hw,
		ArXivBaseURL:    arxivSrv.URL,
		HFBaseURL:       hfSrv.URL,
	})
	if !trends.WebSearchUsed || len(trends.WebErrors) != 0 {
		t.Fatalf("unexpected web search state: %+v", trends)
	}
	for _, q := range capturedQueries {
		if strings.Contains(strings.ToLower(q), "client-secret") || strings.Contains(strings.ToLower(q), "obserp") {
			t.Fatalf("private identifier leaked in external query: %q", q)
		}
	}
	foundLivePaper := false
	for _, p := range trends.Papers {
		if p.Source == "arxiv_live" && p.ID == "arXiv:2611.01234" {
			foundLivePaper = true
		}
	}
	if !foundLivePaper || len(trends.TrendingModels) == 0 || trends.TrendingModels[0].RepoID != "mlx-community/Qwen3-8B-4bit" {
		t.Fatalf("missing live arXiv/HF trends: papers=%+v models=%+v", trends.Papers, trends.TrendingModels)
	}

	// Offline research mode still returns curated papers + models.
	offlineTrends := FetchResearchTrends(ctx, ev, AdvisorOptions{IncludeInternet: false, Hardware: hw})
	if offlineTrends.WebSearchUsed || len(offlineTrends.Papers) < 8 || len(offlineTrends.TrendingModels) == 0 {
		t.Fatalf("offline trends incomplete: %+v", offlineTrends)
	}

	// Proposals include both fine-tune and from-scratch strategies with hardware fit.
	proposals := BuildStrategyProposals(ev, trends)
	var hasFineTune, hasFromScratch, hasChinchilla bool
	for _, pr := range proposals {
		if pr.Strategy == "finetune" {
			hasFineTune = true
		}
		if pr.Strategy == "from_scratch" {
			hasFromScratch = true
			for _, pid := range pr.PaperIDs {
				if pid == "arXiv:2203.15556" {
					hasChinchilla = true
				}
			}
		}
	}
	if !hasFineTune || !hasFromScratch || !hasChinchilla {
		t.Fatalf("proposals missing finetune/from_scratch/chinchilla: %+v", proposals)
	}

	sysP, usrP := BuildAdvisorPrompt(ev, trends, proposals, "th")
	if !strings.Contains(sysP, "Thai") || !strings.Contains(usrP, "arXiv:2611.01234") {
		t.Fatalf("unexpected prompt output")
	}

	rep := AdvisorReport{
		GeneratedAt: ev.ScannedAt,
		Evidence:    ev,
		Research:    trends,
		Proposals:   proposals,
		LocalAI:     LocalAIAnalysis{Used: true, Provider: "mlx", Model: "qwen3.5:9b-q4_K_M", Markdown: "## Plan"},
	}
	if err := store.SaveAdvisorReport(rep); err != nil {
		t.Fatal(err)
	}
	loaded, ok := store.LoadAdvisorReport(t.Context())
	if !ok || loaded.LocalAI.Markdown != "## Plan" {
		t.Fatalf("LoadAdvisorReport failed: ok=%v rep=%+v", ok, loaded)
	}
}

func TestResearchStaysAtConfiguredEndpoints(t *testing.T) {
	var requests, redirected atomic.Int32
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		redirected.Add(1)
	}))
	defer destination.Close()
	endpoint := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		http.Redirect(w, r, destination.URL, http.StatusTemporaryRedirect)
	}))
	defer endpoint.Close()
	trends := FetchResearchTrends(t.Context(), DiskEvidence{}, AdvisorOptions{
		IncludeInternet: true, ArXivBaseURL: endpoint.URL, HFBaseURL: endpoint.URL,
		HTTPClient: endpoint.Client(),
	})
	if requests.Load() == 0 || redirected.Load() != 0 || len(trends.WebErrors) == 0 {
		t.Fatalf("requests=%d redirected=%d errors=%v", requests.Load(), redirected.Load(), trends.WebErrors)
	}
}

func TestWebScanRootsNarrowTheConfiguredHome(t *testing.T) {
	home := safeTempDir(t)
	workspace := filepath.Join(home, "projects", "sample")
	hidden := filepath.Join(home, ".settings")
	for _, dir := range []string{workspace, hidden} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, input := range []string{workspace, "~/projects/sample"} {
		roots, err := WebScanRoots(home, []string{input})
		if err != nil || len(roots) != 1 {
			t.Fatalf("valid root: %v %v", roots, err)
		}
	}
	for _, input := range []string{home, filepath.Dir(home), hidden, safeTempDir(t), ""} {
		if _, err := WebScanRoots(home, []string{input}); err == nil {
			t.Errorf("accepted %q", input)
		}
	}

	fakeOSHome := safeTempDir(t)
	fakeDocs := filepath.Join(fakeOSHome, "Documents")
	if err := os.MkdirAll(fakeDocs, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", fakeOSHome)
	if _, err := WebScanRoots("", nil); !errors.Is(err, ErrScanRootsRequired) {
		t.Fatalf("empty roots with empty home = %v, want ErrScanRootsRequired", err)
	}
	if _, err := WebScanRoots(home, nil); !errors.Is(err, ErrScanRootsRequired) {
		t.Fatalf("empty roots with configured home = %v, want ErrScanRootsRequired", err)
	}
	for _, bad := range []string{"/etc", filepath.Dir(fakeOSHome), fakeOSHome, workspace} {
		if _, err := WebScanRoots("", []string{bad}); err == nil {
			t.Errorf("WebScanRoots(\"\", [%q]) unexpectedly accepted path outside home boundary", bad)
		}
	}
	for _, good := range []string{fakeDocs, "~/Documents"} {
		roots, err := WebScanRoots("", []string{good})
		if err != nil || len(roots) != 1 {
			t.Fatalf("WebScanRoots(\"\", [%q]) = (%v, %v), want resolved path under HOME", good, roots, err)
		}
	}

	t.Setenv("HOME", "")
	if _, err := WebScanRoots("", []string{fakeDocs}); err == nil {
		t.Fatalf("expected error when home is unset and HOME is unreadable/empty")
	}
}

func TestReportLinksUseArxivAbstracts(t *testing.T) {
	for input, want := range map[string]string{
		"http://arxiv.org/abs/2611.01234v1":      "https://arxiv.org/abs/2611.01234v1",
		"https://example.invalid/abs/2611.01234": "",
		"https://arxiv.org/other":                "",
	} {
		if got := paperURL(input); got != want {
			t.Errorf("paperURL(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestAdvisorDefaultModel(t *testing.T) {
	for _, role := range []string{"coding", "thai"} {
		m, _ := chooseHardwareBaseModel(HardwareSummary{RAMGB: 32}, role)
		if !strings.Contains(m, DefaultMLXChat) {
			t.Error(m)
		}
	}
}
