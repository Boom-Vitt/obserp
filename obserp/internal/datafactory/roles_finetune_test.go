package datafactory

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func confirmTestPipelineRoots(t *testing.T, ctx context.Context, store *Store, roots ...string) {
	t.Helper()
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, roots); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots(%v): %v", roots, err)
	}
}

func TestBotRolesDatasetFineTuneFeedbackAndThreeWayBenchmark(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-store")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	home := filepath.Join(tmp, "home")
	proj := filepath.Join(home, "obserp")
	projSecret := filepath.Join(home, "secret-client")
	_ = os.MkdirAll(proj, 0o755)
	_ = os.MkdirAll(projSecret, 0o755)

	// 1. Default role seeding + base_nofinetune control enforcement.
	roles, err := store.ListBotRoles(ctx)
	if err != nil {
		t.Fatalf("ListBotRoles: %v", err)
	}
	if len(roles) < 6 || !roles[0].IsBaseline || roles[0].ID != "base_nofinetune" {
		t.Fatalf("expected base_nofinetune first + 5 seeded domain roles, got %+v", roles)
	}
	if err := store.DeleteBotRole(ctx, "base_nofinetune"); err == nil {
		t.Fatal("expected deleting base_nofinetune to be refused")
	}

	// Custom role CRUD.
	custom, err := store.UpsertBotRole(ctx, CreateRoleInput{
		ID:             "thai_tax_bot",
		Name:           "Thai Tax Audit Bot",
		Domain:         "erp_accounting",
		SystemPrompt:   "Audit Thai VAT 7% and integer satang accuracy cleanly.",
		FilterKeywords: []string{"vat", "satang", "ภาษี"},
	})
	if err != nil || custom.ID != "thai_tax_bot" || custom.IsBaseline {
		t.Fatalf("UpsertBotRole failed: %+v err=%v", custom, err)
	}

	// 2. Save sessions (one excluded, several Thai ERP + coding pairs with synthetic secret to verify redaction & exclusion).
	ts := "2026-11-26T12:00:00Z"
	m := "claude-sonnet-4-5"
	if _, err := store.Save("claude-code", "erp-1", []ParsedMessage{
		{Role: "user", Text: "คำนวณ VAT 7% สำหรับยอด 10000 บาทเป็นสตางค์ (token sk-abcdefghijklmnop123456789)", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "ยอดฐาน 1000000 สตางค์ VAT 7% = 70000 สตางค์ รวม 1070000 สตางค์", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "หัก ณ ที่จ่าย ภ.ง.ด.53 3% คำนวณอย่างไรใน ledger", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "หัก ณ ที่จ่าย 3% จากฐานก่อน VAT = 30000 สตางค์ บันทึกลง ledger WHT payable", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "Explain Credit Note VAT adjustment in Thai accounting", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Issue a Credit Note referencing original tax invoice and reduce VAT 7% satang ledger.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "How does satang rounding work on multi-line invoice totals?", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Accumulate line totals in integer BIGINT satang and compute VAT 7% once cleanly.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "Check customer receivable aging report in SQL ledger", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Filter unpaid invoices by due_date and sum remaining satang balance.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "Audit PND.3 vendor withholding certificate export", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Export PND.3 tax certificate using integer satang WHT deduction rows.", TS: &ts, Model: &m, CWD: &proj},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Save("codex", "excluded-sess", []ParsedMessage{
		{Role: "user", Text: "SECRET_VAT_LEAK_PROMPT for hidden client", TS: &ts, Model: &m, CWD: &projSecret},
		{Role: "assistant", Text: "SECRET_VAT_LEAK_ANSWER", TS: &ts, Model: &m, CWD: &projSecret},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Exclude(projSecret, false); err != nil {
		t.Fatal(err)
	}

	// Build dataset for erp_accountant -> must split train/valid cleanly, redact API key, and exclude secret-client.
	ds, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset: %v", err)
	}
	if ds.TrainExamples == 0 || ds.ValidExamples == 0 {
		t.Fatalf("expected non-empty train and valid splits: %+v", ds)
	}
	trainRaw, _ := os.ReadFile(ds.TrainFile)
	validRaw, _ := os.ReadFile(ds.ValidFile)
	allDataset := string(trainRaw) + string(validRaw)
	if strings.Contains(allDataset, "sk-abcdefghijklmnop") {
		t.Fatal("secret API key leaked unredacted into role dataset")
	}
	if strings.Contains(allDataset, "SECRET_VAT_LEAK") {
		t.Fatal("excluded folder conversation leaked into role dataset")
	}

	// Verify train and valid prompts are strictly disjoint.
	_, trPairs := loadChatJSONLExamples(ds.TrainFile, 100)
	_, vaPairs := loadChatJSONLExamples(ds.ValidFile, 100)
	trainPrompts := make(map[string]bool)
	for _, p := range trPairs {
		trainPrompts[p[0]] = true
	}
	for _, p := range vaPairs {
		if trainPrompts[p[0]] {
			t.Fatalf("overlap between train and valid split: %q", p[0])
		}
	}

	wantTag := store.DerivedModelTag("erp_accountant")
	// 3. Feedback loop improves dataset & writes graph_vector task_memory.
	fbRole, err := store.RecordRoleFeedback(ctx, "erp_accountant", "วิธีตรวจภาษีซื้อต้องห้ามใน satang ledger", "แยกบัญชีภาษีซื้อไม่ขอคืนออกจาก VAT 7% ขอคืนเป็นสตางค์เสมอ", wantTag)
	if err != nil || fbRole.FeedbackCount != 1 {
		t.Fatalf("RecordRoleFeedback failed: %+v err=%v", fbRole, err)
	}

	// 4. Reject fine-tuning baseline control; benchmark erp_accountant with a fine-tuned model active.
	if _, _, err := store.RunRoleFineTune(ctx, FineTuneOptions{RoleID: "base_nofinetune", BaseModel: "qwen3.5:4b-q4_K_M"}); err == nil {
		t.Fatal("expected RunRoleFineTune to reject base_nofinetune")
	}

	if updatedRole := seedFineTunedRole(t, store, "erp_accountant", "qwen3.5:4b-q4_K_M"); updatedRole.ActiveModel != wantTag || updatedRole.Status != "finetuned" {
		t.Fatalf("unexpected updated role: %+v", updatedRole)
	}

	// 5. Run 3-way benchmark comparing raw open-source base vs fine-tuned role vs Gemini 4 Carbon baseline.
	// Class C (D3h): a reply the gate refuses is stored nowhere, neither in the report file nor in SQLite.
	for _, reply := range []string{"HN 651187", "Patient name John Smith", "H.N. Tax ID 1101700230708"} {
		// D3i class R (Codex r7: the refusal was ignored and the report went back in HTTP 200): the refusal is
		// honoured, so the reply reaches no answer either.
		got, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{RoleID: "erp_accountant", MaxSamples: 1},
			func(context.Context, string, string, string, float64) (string, error) { return reply, nil })
		if !errors.Is(err, phiguard.ErrBlocked) {
			t.Fatalf("benchmark %q: err = %v, want the patient-data gate", reply, err)
		}
		if raw, _ := json.Marshal(got); strings.Contains(string(raw), strings.Fields(reply)[len(strings.Fields(reply))-1]) {
			t.Errorf("benchmark reply %q returned in the report", reply)
		}
		gdb, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		var n int
		if err := gdb.QueryRowContext(ctx, `SELECT count(*) FROM gv_benchmark_runs WHERE instr(report_json, ?) > 0`,
			strings.Fields(reply)[len(strings.Fields(reply))-1]).Scan(&n); err != nil || n != 0 {
			t.Errorf("benchmark reply %q stored in SQLite: %d rows (err %v)", reply, n, err)
		}
	}

	rep, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:     "erp_accountant",
		MaxSamples: 3,
	}, func(_ context.Context, model, _, userPrompt string, _ float64) (string, error) {
		if model == wantTag {
			return "ยอดฐาน 1000000 สตางค์ VAT 7% = 70000 สตางค์ หัก ณ ที่จ่าย 3% ภ.ง.ด.53 = 30000 สตางค์ บันทึก Credit Note ใน ledger SATANG WHT payable ครบถ้วน", nil
		}
		return "Here is a general generic overview about taxation calculations.", nil
	})
	if err != nil {
		t.Fatalf("RunThreeWayBenchmark: %v", err)
	}
	if len(rep.Tracks) != 3 || len(rep.Cases) < 2 {
		t.Fatalf("unexpected benchmark tracks/cases: tracks=%d cases=%d", len(rep.Tracks), len(rep.Cases))
	}
	baseTrack := rep.Tracks[0]
	ftTrack := rep.Tracks[1]
	gemTrack := rep.Tracks[2]
	if baseTrack.Track != "opensource_base" || ftTrack.Track != "opensource_finetuned" || gemTrack.Track != "gemini_4_carbon" {
		t.Fatalf("unexpected track order: %+v", rep.Tracks)
	}
	if ftTrack.QualityDeltaVsBase <= 0 || ftTrack.AvgQualityScore <= baseTrack.AvgQualityScore {
		t.Fatalf("expected finetuned track to beat untuned base track: base=%.1f ft=%.1f delta=%.1f",
			baseTrack.AvgQualityScore, ftTrack.AvgQualityScore, ftTrack.QualityDeltaVsBase)
	}
	if gemTrack.MeasurementKind != "published_reference" || gemTrack.SamplesEvaluated != 0 || gemTrack.WhPer1KPrompts != 0 || gemTrack.GCO2ePer1KPrompts != 0 || gemTrack.ElectricityUSDPer1K != 0 || gemTrack.APICostUSDPer1K <= 0 || len(gemTrack.MetricsUnavailable) < 5 {
		t.Fatalf("unexpected Gemini 4 Carbon reference track: %+v", gemTrack)
	}
	if ftTrack.PromptSource == "" {
		t.Fatalf("expected prompt_source on finetuned track: %+v", ftTrack)
	}

	runs, err := store.ListBenchmarkRuns(ctx, "erp_accountant", 5)
	if err != nil || len(runs) != 1 {
		t.Fatalf("ListBenchmarkRuns: len=%d err=%v", len(runs), err)
	}

	if err := store.DeleteBotRole(ctx, "thai_tax_bot"); err != nil {
		t.Fatalf("DeleteBotRole: %v", err)
	}
}

func TestBotRolesSecurityIsolationRedirectsAndMLXOffline(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeADir := filepath.Join(tmp, "store-a")
	storeBDir := filepath.Join(tmp, "store-b")
	_ = os.MkdirAll(storeADir, 0o700)
	_ = os.MkdirAll(storeBDir, 0o700)
	storeA := NewStore(storeADir)
	defer func() { _ = storeA.Close() }()
	storeB := NewStore(storeBDir)
	defer func() { _ = storeB.Close() }()

	tagA := storeA.DerivedModelTag("erp_accountant")
	tagB := storeB.DerivedModelTag("erp_accountant")
	if tagA == tagB || !IsDerivedModelName(tagA) || !IsDerivedModelName("obserp-erp_accountant:latest") {
		t.Fatalf("expected distinct derived tags: tagA=%q tagB=%q", tagA, tagB)
	}
	if _, err := storeA.RecordRoleFeedback(ctx, "erp_accountant", "VAT satang", "70000 satang", tagA); err != nil {
		t.Fatal(err)
	}
	seedFineTunedRole(t, storeA, "erp_accountant", "qwen3.5:4b-q4_K_M")
	if !storeA.OwnsDerivedModel(ctx, tagA) {
		t.Fatalf("storeA should own %q", tagA)
	}
	if storeB.OwnsDerivedModel(ctx, tagA) {
		t.Fatalf("storeB must NOT own storeA tag %q", tagA)
	}
	if storeA.OwnsDerivedModel(ctx, "obserp-erp_accountant:latest") {
		t.Fatal("legacy un-namespaced tag must not verify ownership")
	}

	// Refuse remote Hub IDs for mlx_lora offline.
	if _, _, err := storeA.RunRoleFineTune(ctx, FineTuneOptions{
		RoleID:    "erp_accountant",
		Method:    "mlx_lora",
		BaseModel: "mlx-community/Qwen2.5-3B-Instruct-4bit",
	}); err == nil || !strings.Contains(err.Error(), "offline local model directory") {
		t.Fatalf("expected offline local dir rejection for remote Hub ID, got %v", err)
	}

	// Benchmark rejects derived base or foreign derived finetuned tag.
	if _, err := storeB.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      "qwen3.5:4b-q4_K_M",
		FineTunedModel: tagA,
	}, func(context.Context, string, string, string, float64) (string, error) { return "ok", nil }); err == nil {
		t.Fatal("expected benchmark to reject foreign derived finetuned tag")
	}

	// Symlink directory for mlx_lora and symlink .gguf for llama_finetune are both rejected before running child processes.
	realModelDir := filepath.Join(tmp, "real-mlx-model")
	_ = os.MkdirAll(realModelDir, 0o700)
	_ = os.WriteFile(filepath.Join(realModelDir, "config.json"), []byte(`{"model_type":"qwen3"}`), 0o600)
	symModelDir := filepath.Join(tmp, "sym-mlx-model")
	if err := os.Symlink(realModelDir, symModelDir); err == nil {
		if _, _, mErr := storeA.RunRoleFineTune(ctx, FineTuneOptions{RoleID: "erp_accountant", Method: "mlx_lora", BaseModel: symModelDir}); mErr == nil || !strings.Contains(mErr.Error(), "non-symlink") {
			t.Fatalf("expected non-symlink error for mlx_lora symlink model dir, got %v", mErr)
		}
	}
	realGGUF := filepath.Join(tmp, "real.gguf")
	_ = os.WriteFile(realGGUF, []byte("GGUF"), 0o600)
	symGGUF := filepath.Join(tmp, "sym.gguf")
	if err := os.Symlink(realGGUF, symGGUF); err == nil {
		if _, _, gErr := storeA.RunRoleFineTune(ctx, FineTuneOptions{RoleID: "erp_accountant", Method: "llama_finetune", GGUFPath: symGGUF}); gErr == nil || !strings.Contains(gErr.Error(), "non-symlink") {
			t.Fatalf("expected non-symlink error for llama_finetune symlink gguf, got %v", gErr)
		}
	}
}

func TestBotRolesCreateTaintExclusionsSymlinksAndBenchmarkErrors(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-sec")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	home := filepath.Join(tmp, "home")
	secretDir := filepath.Join(home, "secret-folder")
	okDir := filepath.Join(home, "ok-folder")
	_ = os.MkdirAll(secretDir, 0o700)
	_ = os.MkdirAll(okDir, 0o700)
	if _, err := store.Exclude(secretDir, false); err != nil {
		t.Fatal(err)
	}

	// 1. Excluded OCR row (excluded path or missing provenance) and excluded task_memory (path + linked edge) are excluded.
	_ = os.MkdirAll(store.OCRDir(), 0o700)
	ocrJSONL := strings.Join([]string{
		`{"image":"` + filepath.ToSlash(filepath.Join(secretDir, "inv.png")) + `","source_path":"` + filepath.ToSlash(filepath.Join(secretDir, "docs.jsonl")) + `","text":"EXCLUDED_OCR_LEAK vat 7% satang","split":"train"}`,
		`{"image":"","source_path":"` + filepath.ToSlash(filepath.Join(okDir, "docs.jsonl")) + `","text":"NO_IMAGE_PROVENANCE_LEAK vat 7% satang","split":"train"}`,
		`{"image":"` + filepath.ToSlash(filepath.Join(okDir, "legacy_ok.png")) + `","text":"ALREADY_IMPORTED_NO_SOURCE_PATH_LEAK vat 7% satang","split":"train"}`,
		`{"image":"` + filepath.ToSlash(filepath.Join(okDir, "ok.png")) + `","source_path":"` + filepath.ToSlash(filepath.Join(okDir, "docs.jsonl")) + `","text":"ALLOWED_OCR_RECEIPT ยอด VAT 7% สตางค์ 70000","split":"train"}`,
	}, "\n") + "\n"
	if err := os.WriteFile(filepath.Join(store.OCRDir(), "docs.jsonl"), []byte(ocrJSONL), 0o600); err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"คำถามบัญชี VAT สตางค์ ข้อที่ "+string(rune('A'+i)),
			"คำตอบบัญชี VAT 7% สตางค์ 70000 สำหรับข้อ "+string(rune('A'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.ExecContext(ctx, `
		INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, updated_at) VALUES
		('file:secret1', 'file', 'secret.go', ?, 'disk', 'secret code', 'secret', ?),
		('tm:direct_excluded', 'task_memory', 'Direct excluded mem', ?, 'task', 'EXCLUDED_TM_DIRECT vat satang', 'mem', ?),
		('tm:linked_excluded', 'task_memory', 'Linked excluded mem', '', 'task', 'EXCLUDED_TM_EDGE vat satang', 'mem', ?)`,
		filepath.Join(secretDir, "secret.go"), now,
		filepath.Join(secretDir, "notes.md"), now,
		now,
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES ('tm:linked_excluded', 'file:secret1', 'MENTIONS', 1.0, ?)`, now); err != nil {
		t.Fatal(err)
	}
	// Insert high-matching clean task_memory node via UpsertMemoryNode (gets vector + FTS5 + newest timestamp).
	if err := store.UpsertMemoryNode(ctx, "tm:clean",
		"VAT WHT satang invoice ledger PND",
		"ALLOWED_TM_CLEAN vat wht satang invoice ledger pnd tax accounting 70000",
		"erp_accounting verified note",
		nil, nil,
	); err != nil {
		t.Fatal(err)
	}

	ds, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset: %v", err)
	}
	trBytes, _ := os.ReadFile(ds.TrainFile)
	vaBytes, _ := os.ReadFile(ds.ValidFile)
	allDS := string(trBytes) + string(vaBytes)
	for _, leak := range []string{"EXCLUDED_OCR_LEAK", "NO_IMAGE_PROVENANCE_LEAK", "ALREADY_IMPORTED_NO_SOURCE_PATH_LEAK", "EXCLUDED_TM_DIRECT", "EXCLUDED_TM_EDGE"} {
		if strings.Contains(allDS, leak) {
			t.Fatalf("excluded/untrusted item leaked into dataset: %s", leak)
		}
	}
	if !strings.Contains(allDS, "ALLOWED_OCR_RECEIPT") || !strings.Contains(allDS, "ALLOWED_TM_CLEAN") {
		t.Fatalf("expected non-excluded OCR and task_memory items in dataset")
	}

	seedFineTunedRole(t, store, "erp_accountant", "qwen3.5:4b-q4_K_M")

	// 4. Symlink role directory must be refused before writing train/valid.jsonl.
	evilDir := filepath.Join(tmp, "evil-target")
	_ = os.MkdirAll(evilDir, 0o700)
	_ = os.Symlink(evilDir, store.RoleDir("sales_crm"))
	if _, bErr := store.BuildRoleDataset(ctx, "sales_crm"); bErr == nil || !strings.Contains(bErr.Error(), "symlink") {
		t.Fatalf("expected symlink roleDir error, got %v", bErr)
	}
	if ents, _ := os.ReadDir(evilDir); len(ents) != 0 {
		t.Fatal("symlink target directory should remain empty")
	}

	// 5. Fail-closed readExclusions error when exclude.txt is unreadable directory.
	storeBadDir := filepath.Join(tmp, "df-bad-ex")
	_ = os.MkdirAll(storeBadDir, 0o700)
	storeBad := NewStore(storeBadDir)
	defer func() { _ = storeBad.Close() }()
	_ = os.MkdirAll(storeBad.ExcludeFile(), 0o700)
	if _, bErr := storeBad.BuildRoleDataset(ctx, "erp_accountant"); bErr == nil || !strings.Contains(bErr.Error(), "read exclusions") {
		t.Fatalf("expected fail-closed readExclusions error, got %v", bErr)
	}

	// 6. Benchmark rejects identical models and excludes error turns cleanly from averages.
	if _, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      "qwen3.5:4b-q4_K_M",
		FineTunedModel: "qwen3.5:4b-q4_K_M",
	}, func(context.Context, string, string, string, float64) (string, error) { return "ok", nil }); err == nil {
		t.Fatal("expected identical base/finetuned model rejection")
	}
	callIdx := 0
	rep, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:     "erp_accountant",
		MaxSamples: 2,
	}, func(_ context.Context, model, _, _ string, _ float64) (string, error) {
		callIdx++
		if !IsDerivedModelName(model) && callIdx == 1 {
			return "", context.DeadlineExceeded
		}
		return "VAT 7% สตางค์ 70000 ภ.ง.ด.53 30000 ledger", nil
	})
	if err != nil {
		t.Fatalf("RunThreeWayBenchmark with partial error: %v", err)
	}
	if rep.Tracks[0].ErrorsCount != 1 || rep.Tracks[0].SamplesEvaluated != 1 || rep.Cases[0].BaseError == "" {
		t.Fatalf("expected error case excluded from base sample count and average: track0=%+v case0=%+v", rep.Tracks[0], rep.Cases[0])
	}
	if rep.Tracks[2].SamplesEvaluated != 0 || rep.Tracks[2].WhPer1KPrompts != 0 || len(rep.Tracks[2].MetricsUnavailable) == 0 {
		t.Fatalf("expected unmeasured Gemini reference metrics: %+v", rep.Tracks[2])
	}

	// 7. Absolute vs relative store root namespace parity, canonical model normalization, inventory filtering & fail-closed checks.
	relPath := filepath.Join(".", "rel-store-sec-test")
	absPath, _ := filepath.Abs(relPath)
	relStore := NewStore(relPath)
	absStore := NewStore(absPath)
	if relStore.DerivedModelNamespace() != absStore.DerivedModelNamespace() {
		t.Fatalf("relative vs abs namespace mismatch: %q != %q", relStore.DerivedModelNamespace(), absStore.DerivedModelNamespace())
	}

	otherStoreDir := filepath.Join(tmp, "df-other-sec")
	_ = os.MkdirAll(otherStoreDir, 0o700)
	otherStore := NewStore(otherStoreDir)
	defer func() { _ = otherStore.Close() }()

	rawTag := store.DerivedModelTag("erp_accountant")
	shortTag := strings.TrimSuffix(rawTag, ":latest")
	for _, equiv := range []string{rawTag, shortTag, strings.ToUpper(rawTag)} {
		if !IsDerivedModelName(equiv) || !store.OwnsDerivedModel(ctx, equiv) {
			t.Fatalf("expected canonical derived detection & store ownership for %q", equiv)
		}
		if otherStore.OwnsDerivedModel(ctx, equiv) {
			t.Fatalf("otherStore must not own canonical derived tag %q", equiv)
		}
	}
	if store.OwnsDerivedModel(ctx, rawTag+"@sha256:deadbeef") {
		t.Fatal("digest-pinned derived tag must not validate ownership")
	}

	inv := []string{"qwen3.5:4b-q4_K_M"}
	if matched, ok := ResolveModelInInventory("QWEN3.5:4b-q4_k_m", inv); !ok || matched != "qwen3.5:4b-q4_K_M" {
		t.Fatalf("ResolveModelInInventory failed canonical match: matched=%q ok=%v", matched, ok)
	}

	// RunThreeWayBenchmark with RequireInventory=true rejects unlisted models and equivalent base/ft.
	if _, bErr := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      "qwen3.5:4b-q4_K_M",
		FineTunedModel: "QWEN3.5:4b-q4_K_M",
	}, func(context.Context, string, string, string, float64) (string, error) {
		t.Fatal("chatFn must not run on equivalent canonical models")
		return "", nil
	}); bErr == nil || !strings.Contains(bErr.Error(), "differ") {
		t.Fatalf("expected canonical equivalence refusal in benchmark, got %v", bErr)
	}
	if _, bErr := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:           "erp_accountant",
		BaseModel:        "qwen3.5:4b-q4_K_M",
		FineTunedModel:   rawTag,
		VerifiedModels:   inv, // omits rawTag
		RequireInventory: true,
	}, func(context.Context, string, string, string, float64) (string, error) {
		t.Fatal("chatFn must not run when finetuned model is absent from VerifiedModels")
		return "", nil
	}); bErr == nil || !strings.Contains(bErr.Error(), "inventory") {
		t.Fatalf("expected inventory refusal in RunThreeWayBenchmark, got %v", bErr)
	}
}

func TestBotRolesGraphPackLiveExclusionsAndBenchmarkAttribution(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-live-excl")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	home := filepath.Join(tmp, "home")
	projBenign := filepath.Join(home, "client-later-excluded")
	_ = os.MkdirAll(projBenign, 0o700)
	_ = os.WriteFile(filepath.Join(projBenign, "ledger.go"), []byte("package ledger\n// LEGACY_EXCLUDED_VAT_MARKER satang vat 7%\n"), 0o600)
	projAllowed := filepath.Join(home, "client-allowed-control")
	_ = os.MkdirAll(projAllowed, 0o700)
	_ = os.WriteFile(filepath.Join(projAllowed, "vat_ok.go"), []byte("package vatok\n// ALLOWED_CONTROL_VAT_MARKER satang vat 7%\n"), 0o600)

	confirmTestPipelineRoots(t, ctx, store, projBenign, projAllowed)
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{projBenign, projAllowed},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}
	// Verify file/chunk node is searchable before exclusion, then link a 1-hop memory, a 2-hop task chain,
	// an unrelated clean memory, and a SIMILAR_TO edge between the allowed control and excluded file.
	beforePack, err := store.BuildContextPack(ctx, "LEGACY_EXCLUDED_VAT_MARKER", ContextPackOptions{BudgetTokens: 1024, MaxHops: 2})
	if err != nil || len(beforePack.Nodes) == 0 {
		t.Fatalf("expected pre-exclusion node hit, got nodes=%d err=%v", len(beforePack.Nodes), err)
	}
	excludedFileNodeID := beforePack.Nodes[0].ID
	if err := store.UpsertMemoryNode(ctx, "tm:benign_linked",
		"VAT satang memory",
		"LINKED_EXCLUDED_MEM_MARKER satang vat ledger",
		"erp_accounting",
		[]string{excludedFileNodeID},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode: %v", err)
	}
	allowedPack, err := store.BuildContextPack(ctx, "ALLOWED_CONTROL_VAT_MARKER", ContextPackOptions{BudgetTokens: 1024, MaxHops: 1})
	if err != nil || len(allowedPack.Nodes) == 0 {
		t.Fatalf("expected pre-exclusion allowed control node hit, got nodes=%d err=%v", len(allowedPack.Nodes), err)
	}
	liveDB, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	liveNow := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, liveDB, []GraphNode{{
		ID:        "task:live_t1",
		Kind:      "task",
		Label:     "Live multi-hop audit",
		Source:    "long_term_task",
		Content:   "Task goal without path",
		Summary:   "task summary",
		MTime:     time.Now().Unix(),
		TokenEst:  8,
		EmbedMode: "hash256",
		Vec:       ComputeHashVector("Live multi-hop audit", "Task goal without path"),
		UpdatedAt: liveNow,
	}}); err != nil {
		t.Fatalf("insert live task node: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:live_t1:step1",
		"Live step 1 ledger",
		"LIVE_STEP_EXCLUDED_MARKER satang vat",
		"erp_accounting",
		[]string{"task:live_t1", excludedFileNodeID},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode live step1: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:live_t1:final",
		"Live final report ledger",
		"LIVE_FINAL_EXCLUDED_MARKER satang vat",
		"erp_accounting",
		[]string{"task:live_t1"},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode live final: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "tm:live_unrelated_clean",
		"Live clean memory",
		"LIVE_UNRELATED_CLEAN_MARKER satang vat ledger",
		"erp_accounting",
		nil,
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode live unrelated clean: %v", err)
	}
	if _, err := liveDB.ExecContext(ctx, `INSERT OR REPLACE INTO gv_edges(src_id, dst_id, relation, weight, updated_at) VALUES (?, ?, 'SIMILAR_TO', 0.9, ?)`, allowedPack.Nodes[0].ID, excludedFileNodeID, liveNow); err != nil {
		t.Fatalf("insert SIMILAR_TO edge: %v", err)
	}

	// Simulate newly updated exclude.txt WITHOUT running Exclude() pruning -> BuildContextPack, BuildRoleDataset (train/valid), finetune, and benchmark must ALL suppress 1-hop & 2-hop excluded chains while preserving allowed controls (including across SIMILAR_TO).
	forms := canonicalFolderForms(projBenign)
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(forms, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	afterPack, err := store.BuildContextPack(ctx, "LEGACY_EXCLUDED_VAT_MARKER LINKED_EXCLUDED_MEM_MARKER LIVE_STEP_EXCLUDED_MARKER LIVE_FINAL_EXCLUDED_MARKER ALLOWED_CONTROL_VAT_MARKER LIVE_UNRELATED_CLEAN_MARKER vat satang", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("BuildContextPack after out-of-band exclusion: %v", err)
	}
	liveForbidden := []string{
		"LEGACY_EXCLUDED_VAT_MARKER",
		"LINKED_EXCLUDED_MEM_MARKER",
		"LIVE_STEP_EXCLUDED_MARKER",
		"LIVE_FINAL_EXCLUDED_MARKER",
	}
	for _, m := range liveForbidden {
		if strings.Contains(afterPack.FormattedPrompt, m) {
			t.Fatalf("excluded/transitive marker %s leaked into BuildContextPack: pack=%+v", m, afterPack)
		}
	}
	for _, n := range afterPack.Nodes {
		if strings.Contains(n.Snippet, "LEGACY_EXCLUDED_VAT_MARKER") ||
			strings.Contains(n.Snippet, "LINKED_EXCLUDED_MEM_MARKER") ||
			strings.Contains(n.Snippet, "LIVE_STEP_EXCLUDED_MARKER") ||
			strings.Contains(n.Snippet, "LIVE_FINAL_EXCLUDED_MARKER") ||
			strings.Contains(n.Path, "client-later-excluded") ||
			n.ID == "tm:benign_linked" ||
			strings.HasPrefix(n.ID, "task_memory:live_t1:") {
			t.Fatalf("excluded node returned in BuildContextPack.Nodes: %+v", n)
		}
	}
	if len(afterPack.Nodes) == 0 || !strings.Contains(afterPack.FormattedPrompt, "ALLOWED_CONTROL_VAT_MARKER") || !strings.Contains(afterPack.FormattedPrompt, "LIVE_UNRELATED_CLEAN_MARKER") {
		t.Fatalf("expected allowed control & unrelated clean memory to remain in BuildContextPack, got pack=%+v", afterPack)
	}

	// Record safe feedback, verify BuildRoleDataset train/valid files omit all 1-hop & 2-hop excluded markers,
	// activate a fine-tuned model, then add a newer completed mlx_lora run (artifact only, empty active_model)
	// and assert the benchmark never credits that run + never leaks newly excluded graph text.
	tag := store.DerivedModelTag("erp_accountant")
	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"สรุปยอด VAT 7% สตางค์ ชุดที่ "+string(rune('1'+i)),
			"ยอด VAT 7% เป็นสตางค์ 70000 ครบถ้วน ชุดที่ "+string(rune('1'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}
	dsSum, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset after direct exclude.txt edit: %v", err)
	}
	if dsSum.TrainExamples == 0 || dsSum.ValidExamples == 0 {
		t.Fatalf("expected usable train/valid examples after direct exclude.txt edit, got %+v", dsSum)
	}
	for _, fpath := range []string{dsSum.TrainFile, dsSum.ValidFile} {
		rawDS, rErr := os.ReadFile(fpath)
		if rErr != nil {
			t.Fatalf("read dataset file %s: %v", fpath, rErr)
		}
		for _, m := range liveForbidden {
			if strings.Contains(string(rawDS), m) {
				t.Fatalf("excluded/transitive marker %s leaked into dataset file %s", m, fpath)
			}
		}
	}
	seedFineTunedRole(t, store, "erp_accountant", "qwen3.5:4b-q4_K_M")

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `
		INSERT INTO gv_finetune_runs(id, role_id, method, base_model, output_model, status, artifact_path, started_at, finished_at)
		VALUES ('ft-newer-peft', 'erp_accountant', 'mlx_lora', 'qwen3.5:4b-q4_K_M', '', 'completed', '/tmp/adapters', '2099-01-01T00:00:00Z', '2099-01-01T00:01:00Z')`); err != nil {
		t.Fatal(err)
	}

	var benchPrompts strings.Builder
	rep, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:     "erp_accountant",
		BaseModel:  "qwen3.5:4b-q4_K_M",
		MaxSamples: 2,
	}, func(_ context.Context, model, _, usrP string, _ float64) (string, error) {
		benchPrompts.WriteString(usrP)
		if CanonicalModelName(model) == CanonicalModelName(tag) {
			return "VAT 7% สตางค์ 70000 ภ.ง.ด.53 ledger", nil
		}
		return "generic tax reply", nil
	})
	if err != nil {
		t.Fatalf("RunThreeWayBenchmark: %v", err)
	}
	for _, marker := range append(liveForbidden, "") {
		if marker == "" {
			continue
		}
		if strings.Contains(benchPrompts.String(), marker) {
			t.Fatalf("excluded/transitive marker %s leaked into benchmark prompts", marker)
		}
	}
	if rep.Tracks[1].AdaptationKind == "peft_lora" {
		t.Fatalf("the newer mlx_lora run was credited for %s", tag)
	}

	unknownRep, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      "qwen3.5:4b-q4_K_M",
		FineTunedModel: "qwen3.5:9b-q4_K_M",
		MaxSamples:     2,
	}, func(context.Context, string, string, string, float64) (string, error) {
		return "VAT 7% สตางค์ ledger", nil
	})
	if err != nil {
		t.Fatalf("RunThreeWayBenchmark unknown stock model: %v", err)
	}
	if unknownRep.Tracks[1].AdaptationKind != "unknown" {
		t.Fatalf("expected AdaptationKind=unknown for unrecorded stock model, got %q", unknownRep.Tracks[1].AdaptationKind)
	}

	// Exclude() also prunes indexed graph nodes cleanly.
	if _, err := store.Exclude(projBenign, false); err != nil {
		t.Fatal(err)
	}
	var rem int
	if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%LEGACY_EXCLUDED_VAT_MARKER%'`).Scan(&rem); err != nil || rem != 0 {
		t.Fatalf("expected Exclude() to prune gv_nodes matching excluded folder, count=%d err=%v", rem, err)
	}

	// Unavailable provenance lookup (e.g. broken gv_edges with non-empty exclude.txt) must fail closed in BOTH BuildRoleDataset and BuildContextPack.
	provDir := filepath.Join(tmp, "df-broken-prov")
	_ = os.MkdirAll(provDir, 0o700)
	provStore := NewStore(provDir)
	defer func() { _ = provStore.Close() }()
	if _, err := provStore.Exclude(filepath.Join(tmp, "some-excluded"), false); err != nil {
		t.Fatal(err)
	}
	if err := provStore.UpsertMemoryNode(ctx, "tm:p1", "VAT satang", "vat satang check", "erp", nil, nil); err != nil {
		t.Fatal(err)
	}
	pDB, err := provStore.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pDB.ExecContext(ctx, `DROP TABLE gv_edges`); err != nil {
		t.Fatal(err)
	}
	if _, dErr := provStore.BuildRoleDataset(ctx, "erp_accountant"); dErr == nil || !strings.Contains(dErr.Error(), "provenance") {
		t.Fatalf("expected fail-closed provenance error in BuildRoleDataset, got %v", dErr)
	}
	if _, pErr := provStore.BuildContextPack(ctx, "vat satang", ContextPackOptions{BudgetTokens: 512, MaxHops: 1}); pErr == nil || !strings.Contains(pErr.Error(), "provenance") {
		t.Fatalf("expected fail-closed provenance error in BuildContextPack, got %v", pErr)
	}
}

func TestExcludePrunesDependentTaskMemoryAcrossReopen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-exclude-reopen")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	projExcluded := filepath.Join(home, "client-exclude-prune")
	_ = os.MkdirAll(projExcluded, 0o700)
	_ = os.WriteFile(filepath.Join(projExcluded, "secret_vat.go"), []byte("package svat\n// EXCLUDE_PRUNE_FILE_MARKER satang vat 7%\n"), 0o600)
	projUnrelated := filepath.Join(home, "client-unrelated-allowed")
	_ = os.MkdirAll(projUnrelated, 0o700)
	_ = os.WriteFile(filepath.Join(projUnrelated, "allowed_vat.go"), []byte("package avat\n// UNRELATED_ALLOWED_MARKER satang vat 7%\n"), 0o600)

	confirmTestPipelineRoots(t, ctx, store, projExcluded, projUnrelated)
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{projExcluded, projUnrelated},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}

	exclPack, err := store.BuildContextPack(ctx, "EXCLUDE_PRUNE_FILE_MARKER", ContextPackOptions{BudgetTokens: 1024, MaxHops: 1})
	if err != nil || len(exclPack.Nodes) == 0 {
		t.Fatalf("expected pre-exclude file node, got nodes=%d err=%v", len(exclPack.Nodes), err)
	}
	excludedNodeID := exclPack.Nodes[0].ID

	// 1-hop linked memory (no excluded path text in its own fields).
	if err := store.UpsertMemoryNode(ctx, "tm:linked_to_excluded",
		"Approved ledger note",
		"LINKED_PRUNED_MEM_MARKER satang vat ledger",
		"erp_accounting",
		[]string{excludedNodeID},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode linked: %v", err)
	}

	// 2-hop task provenance chain: file -> task_memory:step -> task -> task_memory:final.
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, db, []GraphNode{{
		ID:        "task:t1",
		Kind:      "task",
		Label:     "Audit task chain",
		Source:    "long_term_task",
		Content:   "Task goal without folder path",
		Summary:   "task summary",
		MTime:     time.Now().Unix(),
		TokenEst:  8,
		EmbedMode: "hash256",
		Vec:       ComputeHashVector("Audit task chain", "Task goal without folder path"),
		UpdatedAt: now,
	}}); err != nil {
		t.Fatalf("insert task node: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:t1:step1",
		"Step 1 ledger",
		"STEP_CHAIN_EXCLUDED_MARKER satang vat",
		"erp_accounting",
		[]string{"task:t1", excludedNodeID},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode step1: %v", err)
	}
	if err := store.UpsertMemoryNode(ctx, "task_memory:t1:final",
		"Final report ledger",
		"FINAL_CHAIN_EXCLUDED_MARKER satang vat",
		"erp_accounting",
		[]string{"task:t1"},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode final: %v", err)
	}

	// Unrelated clean memory must remain usable after Exclude().
	if err := store.UpsertMemoryNode(ctx, "tm:unrelated_clean",
		"Clean ledger memory",
		"UNRELATED_CLEAN_MEM_MARKER satang vat ledger",
		"erp_accounting",
		nil,
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode clean: %v", err)
	}
	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"คำนวณ VAT 7% สตางค์ ข้อที่ "+string(rune('1'+i)),
			"ยอด VAT 7% สตางค์ 70000 ภ.ง.ด.53 ข้อที่ "+string(rune('1'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}

	// Invoke the real Store.Exclude entry point, close, and reopen from disk.
	if _, err := store.Exclude(projExcluded, false); err != nil {
		t.Fatalf("Store.Exclude: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatalf("store.Close: %v", err)
	}

	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatalf("reopened.openGraphDB: %v", err)
	}

	forbiddenMarkers := []string{
		"EXCLUDE_PRUNE_FILE_MARKER",
		"LINKED_PRUNED_MEM_MARKER",
		"STEP_CHAIN_EXCLUDED_MARKER",
		"FINAL_CHAIN_EXCLUDED_MARKER",
	}
	for _, marker := range forbiddenMarkers {
		var nodeCnt, ftsCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ?`, "%"+marker+"%").Scan(&nodeCnt); err != nil || nodeCnt != 0 {
			t.Fatalf("expected 0 gv_nodes for %s after Exclude+reopen, count=%d err=%v", marker, nodeCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ?`, "%"+marker+"%").Scan(&ftsCnt); err != nil || ftsCnt != 0 {
			t.Fatalf("expected 0 gv_fts for %s after Exclude+reopen, count=%d err=%v", marker, ftsCnt, err)
		}
	}
	var allowedNodes int
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%UNRELATED_ALLOWED_MARKER%' OR content LIKE '%UNRELATED_CLEAN_MEM_MARKER%'`).Scan(&allowedNodes); err != nil || allowedNodes < 2 {
		t.Fatalf("expected unrelated allowed nodes preserved after Exclude+reopen, count=%d err=%v", allowedNodes, err)
	}

	pack, err := reopened.BuildContextPack(ctx, strings.Join(append(forbiddenMarkers, "UNRELATED_ALLOWED_MARKER", "UNRELATED_CLEAN_MEM_MARKER"), " "), ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("reopened.BuildContextPack: %v", err)
	}
	for _, marker := range forbiddenMarkers {
		if strings.Contains(pack.FormattedPrompt, marker) {
			t.Fatalf("excluded/pruned marker %s leaked into reopened BuildContextPack: %s", marker, pack.FormattedPrompt)
		}
	}
	if !strings.Contains(pack.FormattedPrompt, "UNRELATED_ALLOWED_MARKER") || !strings.Contains(pack.FormattedPrompt, "UNRELATED_CLEAN_MEM_MARKER") {
		t.Fatalf("unrelated allowed evidence missing from reopened BuildContextPack: %s", pack.FormattedPrompt)
	}

	seedFineTunedRole(t, reopened, "erp_accountant", "qwen3.5:4b-q4_K_M")

	var benchDump strings.Builder
	rep, err := reopened.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:     "erp_accountant",
		BaseModel:  "qwen3.5:4b-q4_K_M",
		MaxSamples: 2,
	}, func(_ context.Context, model, _, usrP string, _ float64) (string, error) {
		benchDump.WriteString(usrP)
		if CanonicalModelName(model) == CanonicalModelName(reopened.DerivedModelTag("erp_accountant")) {
			return "VAT 7% สตางค์ 70000 ภ.ง.ด.53 ledger", nil
		}
		return "generic tax reply", nil
	})
	if err != nil || len(rep.Tracks) != 3 {
		t.Fatalf("reopened.RunThreeWayBenchmark = (%+v, %v)", rep, err)
	}
	for _, marker := range forbiddenMarkers {
		if strings.Contains(benchDump.String(), marker) {
			t.Fatalf("excluded/pruned marker %s leaked into reopened benchmark prompt", marker)
		}
	}

	// Error propagation: if gv_edges is unavailable during Store.Exclude prune, Exclude must return an error.
	errDir := filepath.Join(tmp, "df-exclude-err")
	_ = os.MkdirAll(errDir, 0o700)
	errStore := NewStore(errDir)
	defer func() { _ = errStore.Close() }()
	confirmTestPipelineRoots(t, ctx, errStore, projExcluded)
	if _, err := errStore.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:       []string{projExcluded},
		IncludeDisk: true,
	}); err != nil {
		t.Fatalf("errStore pipeline: %v", err)
	}
	errDB, err := errStore.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := errDB.ExecContext(ctx, `DROP TABLE gv_edges`); err != nil {
		t.Fatal(err)
	}
	if _, exErr := errStore.Exclude(projExcluded, false); exErr == nil {
		t.Fatal("expected Store.Exclude to propagate graph prune error when gv_edges is missing")
	}
}

func TestSubfolderExcludeInvalidatesRetainedParentCommunitySummary(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-comm-subexcl")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	parentDir := filepath.Join(home, "retained-parent")
	allowedSub := filepath.Join(parentDir, "allowed-sub")
	secretSub := filepath.Join(parentDir, "secret-sub")
	_ = os.MkdirAll(allowedSub, 0o700)
	_ = os.MkdirAll(secretSub, 0o700)
	_ = os.WriteFile(filepath.Join(allowedSub, "ok.go"), []byte("package okvat\n// RETAINED_PARENT_ALLOWED_MARKER satang vat 7%\n"), 0o600)
	_ = os.WriteFile(filepath.Join(secretSub, "leak.go"), []byte("package leakvat\n// SECRET_SUBFOLDER_SOURCE_MARKER satang vat 7%\n"), 0o600)

	// Using Roots: [home] aggregates retained-parent/* into a single parent community hub at parentDir.
	confirmTestPipelineRoots(t, ctx, store, home)
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{home},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
		SummarizeTopN:      4,
		SummarizeFunc: func(context.Context, string, string) (string, error) {
			return "Summary mentioning CACHED_COMMUNITY_SECRET_MARKER and allowed vat.", nil
		},
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline initial: %v", err)
	}

	sDB, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var parentCommID string
	if err := sDB.QueryRowContext(ctx, `SELECT id FROM gv_nodes WHERE kind = 'community' AND label = 'retained-parent'`).Scan(&parentCommID); err != nil || parentCommID == "" {
		t.Fatalf("expected parent community node for retained-parent, id=%q err=%v", parentCommID, err)
	}
	if err := store.UpsertMemoryNode(ctx, "tm:from_parent_comm",
		"Community summary derived note",
		"COMM_DERIVED_MEM_MARKER satang vat ledger",
		"erp_accounting",
		[]string{parentCommID},
		nil,
	); err != nil {
		t.Fatalf("UpsertMemoryNode: %v", err)
	}
	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"สรุป VAT 7% สตางค์ คอมมูนิตี้ "+string(rune('1'+i)),
			"ยอด VAT 7% สตางค์ 70000 ภ.ง.ด.53 คอมมูนิตี้ "+string(rune('1'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}

	prePack, err := store.BuildContextPack(ctx, "CACHED_COMMUNITY_SECRET_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil || !strings.Contains(prePack.FormattedPrompt, "CACHED_COMMUNITY_SECRET_MARKER") {
		t.Fatalf("expected cached community summary marker before exclusion, pack=%+v err=%v", prePack, err)
	}

	// 1. Direct exclude.txt edit on subfolder ONLY: cached community summary, derived memory, and subfolder file must all be suppressed while allowed sibling remains.
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(secretSub), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	livePack, err := store.BuildContextPack(ctx, "SECRET_SUBFOLDER_SOURCE_MARKER CACHED_COMMUNITY_SECRET_MARKER COMM_DERIVED_MEM_MARKER RETAINED_PARENT_ALLOWED_MARKER vat satang", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("BuildContextPack after direct subfolder exclusion: %v", err)
	}
	for _, m := range []string{"SECRET_SUBFOLDER_SOURCE_MARKER", "CACHED_COMMUNITY_SECRET_MARKER", "COMM_DERIVED_MEM_MARKER"} {
		if strings.Contains(livePack.FormattedPrompt, m) {
			t.Fatalf("marker %s leaked on direct subfolder exclusion: %s", m, livePack.FormattedPrompt)
		}
	}
	if !strings.Contains(livePack.FormattedPrompt, "RETAINED_PARENT_ALLOWED_MARKER") {
		t.Fatalf("expected allowed sibling marker under retained parent after direct subfolder exclusion: %s", livePack.FormattedPrompt)
	}
	ds, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset after direct subfolder exclusion: %v", err)
	}
	for _, fpath := range []string{ds.TrainFile, ds.ValidFile} {
		raw, rErr := os.ReadFile(fpath)
		if rErr != nil {
			t.Fatal(rErr)
		}
		for _, m := range []string{"SECRET_SUBFOLDER_SOURCE_MARKER", "CACHED_COMMUNITY_SECRET_MARKER", "COMM_DERIVED_MEM_MARKER"} {
			if strings.Contains(string(raw), m) {
				t.Fatalf("marker %s leaked into dataset %s", m, fpath)
			}
		}
	}

	// 2. Store.Exclude + Close + reopen invalidates tainted community summary in SQLite/FTS and allows clean rebuild from retained allowed evidence.
	if _, err := store.Exclude(secretSub, false); err != nil {
		t.Fatalf("Store.Exclude(secretSub): %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"SECRET_SUBFOLDER_SOURCE_MARKER", "CACHED_COMMUNITY_SECRET_MARKER", "COMM_DERIVED_MEM_MARKER"} {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes containing %s after Exclude+reopen, got %d err=%v", m, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts containing %s after Exclude+reopen, got %d err=%v", m, fCnt, err)
		}
	}
	var commSummary string
	if err := rDB.QueryRowContext(ctx, `SELECT summary FROM gv_nodes WHERE id = ?`, parentCommID).Scan(&commSummary); err != nil {
		t.Fatalf("expected retained parent community node %s to remain after subfolder Exclude, err=%v", parentCommID, err)
	}
	if strings.HasPrefix(commSummary, "[AI] ") {
		t.Fatalf("expected tainted [AI] community summary to be invalidated, got %q", commSummary)
	}

	reopenPack, err := reopened.BuildContextPack(ctx, "RETAINED_PARENT_ALLOWED_MARKER CACHED_COMMUNITY_SECRET_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil || !strings.Contains(reopenPack.FormattedPrompt, "RETAINED_PARENT_ALLOWED_MARKER") {
		t.Fatalf("expected retained allowed sibling after Exclude+reopen, pack=%+v err=%v", reopenPack, err)
	}

	var sumInputDump strings.Builder
	if _, err := reopened.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:           []string{home},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		SummarizeTopN:   4,
		SummarizeFunc: func(_ context.Context, _, usrP string) (string, error) {
			sumInputDump.WriteString(usrP)
			return "REBUILT_CLEAN_PARENT_SUMMARY satang vat allowed only.", nil
		},
	}); err != nil {
		t.Fatalf("reopened RunWorkflowPipeline rebuild: %v", err)
	}
	for _, m := range []string{"SECRET_SUBFOLDER_SOURCE_MARKER", "CACHED_COMMUNITY_SECRET_MARKER", "COMM_DERIVED_MEM_MARKER"} {
		if strings.Contains(sumInputDump.String(), m) {
			t.Fatalf("marker %s leaked into rebuilt community summarizer prompt: %s", m, sumInputDump.String())
		}
	}
	rebuiltPack, err := reopened.BuildContextPack(ctx, "REBUILT_CLEAN_PARENT_SUMMARY", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil || !strings.Contains(rebuiltPack.FormattedPrompt, "REBUILT_CLEAN_PARENT_SUMMARY") {
		t.Fatalf("expected cleanly rebuilt community summary to be retrievable, pack=%+v err=%v", rebuiltPack, err)
	}
}

func TestCommunitySummaryPolicyRaceSiblingInvalidationAndGraphStats(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Case A: Sibling root pulled into another root's AI summary by label (no edge/path link) + GraphStats filtering + unreadable policy fail-closed.
	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-sibling-comm")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	rootA := filepath.Join(home, "root-a")
	rootB := filepath.Join(home, "root-b")
	_ = os.MkdirAll(rootA, 0o700)
	_ = os.MkdirAll(rootB, 0o700)
	_ = os.WriteFile(filepath.Join(rootA, "a.go"), []byte("package roota\n// ROOT_A_ALLOWED_CONTROL satang vat 7%\n"), 0o600)
	_ = os.WriteFile(filepath.Join(rootB, "b.go"), []byte("package rootb\n// ROOT_B_SIBLING_SECRET root-a satang vat 7%\n"), 0o600)

	confirmTestPipelineRoots(t, ctx, store, rootA, rootB)
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:           []string{rootA, rootB},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		SummarizeTopN:   4,
		SummarizeFunc: func(_ context.Context, _, usrP string) (string, error) {
			if strings.Contains(usrP, "Community: root-a") && strings.Contains(usrP, "ROOT_B_SIBLING_SECRET") {
				return "CACHED_SIBLING_LEAK_MARKER from root-b", nil
			}
			return "Clean summary", nil
		},
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline sibling case: %v", err)
	}

	preStats, err := store.GraphStats(ctx)
	if err != nil {
		t.Fatalf("pre GraphStats: %v", err)
	}
	preStatsJSON, _ := json.Marshal(preStats)
	if !strings.Contains(string(preStatsJSON), "CACHED_SIBLING_LEAK_MARKER") || !strings.Contains(string(preStatsJSON), "root-b") {
		t.Fatalf("expected CACHED_SIBLING_LEAK_MARKER and root-b in pre-exclusion GraphStats before test, got %s", preStatsJSON)
	}

	// Direct exclude.txt edit excluding ONLY root-b -> GraphStats (including LastRun.Roots), ListPipelineRuns, and BuildContextPack must suppress root-b AND the sibling-derived [AI] summary on root-a.
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(rootB), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	liveStats, err := store.GraphStats(ctx)
	if err != nil {
		t.Fatalf("live GraphStats after direct exclude: %v", err)
	}
	liveStatsJSON, _ := json.Marshal(liveStats)
	for _, forbidden := range []string{"CACHED_SIBLING_LEAK_MARKER", "ROOT_B_SIBLING_SECRET", "root-b"} {
		if strings.Contains(string(liveStatsJSON), forbidden) {
			t.Fatalf("GraphStats JSON leaked %q after direct exclude.txt edit: %s", forbidden, liveStatsJSON)
		}
	}
	if !strings.Contains(string(liveStatsJSON), "root-a") {
		t.Fatalf("expected allowed community root-a to remain in GraphStats JSON: %s", liveStatsJSON)
	}
	liveRuns, err := store.ListPipelineRuns(ctx, 5)
	if err != nil {
		t.Fatalf("live ListPipelineRuns: %v", err)
	}
	liveRunsJSON, _ := json.Marshal(liveRuns)
	if strings.Contains(string(liveRunsJSON), "root-b") || !strings.Contains(string(liveRunsJSON), "root-a") {
		t.Fatalf("ListPipelineRuns roots filter mismatch: %s", liveRunsJSON)
	}
	livePack, err := store.BuildContextPack(ctx, "CACHED_SIBLING_LEAK_MARKER ROOT_B_SIBLING_SECRET ROOT_A_ALLOWED_CONTROL", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("live BuildContextPack: %v", err)
	}
	if strings.Contains(livePack.FormattedPrompt, "CACHED_SIBLING_LEAK_MARKER") || strings.Contains(livePack.FormattedPrompt, "ROOT_B_SIBLING_SECRET") {
		t.Fatalf("sibling/cached leak in BuildContextPack after direct exclude.txt: %s", livePack.FormattedPrompt)
	}
	if !strings.Contains(livePack.FormattedPrompt, "ROOT_A_ALLOWED_CONTROL") {
		t.Fatalf("allowed control missing from BuildContextPack: %s", livePack.FormattedPrompt)
	}

	// Store.Exclude(rootB, false) + Close + reopen -> SQL/FTS pruned and [AI] cleared on root-a while root-a allowed file stays intact.
	if _, err := store.Exclude(rootB, false); err != nil {
		t.Fatalf("Store.Exclude(rootB): %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"CACHED_SIBLING_LEAK_MARKER", "ROOT_B_SIBLING_SECRET"} {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes containing %s, got %d err=%v", m, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts containing %s, got %d err=%v", m, fCnt, err)
		}
	}
	var rootASum string
	if err := rDB.QueryRowContext(ctx, `SELECT summary FROM gv_nodes WHERE kind = 'community' AND label = 'root-a'`).Scan(&rootASum); err != nil {
		t.Fatalf("lookup root-a community: %v", err)
	}
	if strings.HasPrefix(rootASum, "[AI] ") {
		t.Fatalf("expected invalidated [AI] summary on root-a after Exclude+reopen, got %q", rootASum)
	}
	reopenPack, err := reopened.BuildContextPack(ctx, "ROOT_A_ALLOWED_CONTROL CACHED_SIBLING_LEAK_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil || !strings.Contains(reopenPack.FormattedPrompt, "ROOT_A_ALLOWED_CONTROL") {
		t.Fatalf("expected allowed control after reopen, pack=%+v err=%v", reopenPack, err)
	}

	// Case C: Unreadable exclude.txt fails closed in GraphStats.
	if err := os.RemoveAll(reopened.ExcludeFile()); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(reopened.ExcludeFile(), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, gErr := reopened.GraphStats(ctx); gErr == nil || !strings.Contains(gErr.Error(), "read exclusions") {
		t.Fatalf("expected fail-closed read exclusions error from GraphStats, got %v", gErr)
	}

	// Case B: Policy change DURING Stage 5 SummarizeFunc must prevent sending later excluded candidates
	// AND discard stale output BEFORE calling opts.Embedder or committing, while preserving allowed controls.
	raceDir := filepath.Join(tmp, "df-stage5-race")
	_ = os.MkdirAll(raceDir, 0o700)
	raceStore := NewStore(raceDir)
	defer func() { _ = raceStore.Close() }()
	raceHome := filepath.Join(tmp, "race-home")
	alphaProj := filepath.Join(raceHome, "alpha-proj")
	betaProj := filepath.Join(raceHome, "beta-proj")
	gammaProj := filepath.Join(raceHome, "gamma-proj")
	_ = os.MkdirAll(alphaProj, 0o700)
	_ = os.MkdirAll(betaProj, 0o700)
	_ = os.MkdirAll(gammaProj, 0o700)
	_ = os.WriteFile(filepath.Join(alphaProj, "ok.go"), []byte("package alpha\n// ALPHA_RACE_ALLOWED_MARKER satang vat\n"), 0o600)
	_ = os.WriteFile(filepath.Join(betaProj, "secret.go"), []byte("package beta\n// BETA_RACE_SECRET_MARKER satang vat\n"), 0o600)
	_ = os.WriteFile(filepath.Join(gammaProj, "ctrl.go"), []byte("package gamma\n// GAMMA_RACE_CONTROL_MARKER satang vat\n"), 0o600)

	initVec := make([]float32, 32)
	initVec[0] = 1
	initEmbedder := func(_ context.Context, texts []string) ([][]float32, string, bool) {
		out := make([][]float32, len(texts))
		for i := range texts {
			out[i] = initVec
		}
		return out, "mock-init", true
	}
	confirmTestPipelineRoots(t, ctx, raceStore, alphaProj, betaProj, gammaProj)
	if _, err := raceStore.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:           []string{alphaProj, betaProj, gammaProj},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		Embedder:        initEmbedder,
		SummarizeTopN:   0,
	}); err != nil {
		t.Fatalf("initial index for race test: %v", err)
	}
	raceDB, err := raceStore.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	// Order candidates deterministically: alpha-proj (1st), gamma-proj (2nd control), beta-proj (3rd excluded mid-run).
	for _, tsUpdate := range []struct {
		lbl string
		ts  string
	}{
		{"alpha-proj", "2099-01-03T00:00:00Z"},
		{"gamma-proj", "2099-01-02T00:00:00Z"},
		{"beta-proj", "2099-01-01T00:00:00Z"},
	} {
		if _, err := raceDB.ExecContext(ctx, `UPDATE gv_nodes SET updated_at = ? WHERE kind = 'community' AND label = ?`, tsUpdate.ts, tsUpdate.lbl); err != nil {
			t.Fatal(err)
		}
	}

	var (
		raceMu      sync.Mutex
		sumInputs   []string
		embedInputs []string
	)
	var excludedMidRun atomic.Bool
	raceRun, err := raceStore.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:           []string{alphaProj, betaProj, gammaProj},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			raceMu.Lock()
			embedInputs = append(embedInputs, texts...)
			raceMu.Unlock()
			return initEmbedder(ctx, texts)
		},
		SummarizeTopN: 4,
		SummarizeFunc: func(_ context.Context, _, usrP string) (string, error) {
			raceMu.Lock()
			sumInputs = append(sumInputs, usrP)
			raceMu.Unlock()
			if strings.Contains(usrP, "Community: alpha-proj") && excludedMidRun.CompareAndSwap(false, true) {
				if _, exErr := raceStore.Exclude(betaProj, false); exErr != nil {
					return "", exErr
				}
				return "STALE_INFLIGHT_SUMMARY_MARKER", nil
			}
			if strings.Contains(usrP, "Community: gamma-proj") {
				return "GAMMA_CONTROL_SUMMARY", nil
			}
			return "UNEXPECTED_BETA_CALL", nil
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline mid-run race: %v", err)
	}

	allSumDump := strings.Join(sumInputs, "\n---\n")
	allEmbedDump := strings.Join(embedInputs, "\n---\n")
	if len(sumInputs) != 2 || !strings.Contains(sumInputs[0], "Community: alpha-proj") || !strings.Contains(sumInputs[1], "Community: gamma-proj") {
		t.Fatalf("expected SummarizeFunc only for alpha-proj then gamma-proj (skipping excluded beta-proj), got %d calls: %s", len(sumInputs), allSumDump)
	}
	if strings.Contains(allSumDump, "Community: beta-proj") || strings.Contains(sumInputs[1], "beta-proj") || strings.Contains(sumInputs[1], "BETA_RACE_SECRET_MARKER") {
		t.Fatalf("excluded candidate or post-exclusion secret metadata sent to SummarizeFunc: %s", allSumDump)
	}
	if strings.Contains(allEmbedDump, "STALE_INFLIGHT_SUMMARY_MARKER") || strings.Contains(allEmbedDump, "beta-proj") || strings.Contains(allEmbedDump, "BETA_RACE_SECRET_MARKER") {
		t.Fatalf("stale or excluded text reached opts.Embedder: %s", allEmbedDump)
	}
	if !strings.Contains(allEmbedDump, "GAMMA_CONTROL_SUMMARY") {
		t.Fatalf("expected allowed control GAMMA_CONTROL_SUMMARY to reach opts.Embedder, got %s", allEmbedDump)
	}
	for _, m := range []string{"STALE_INFLIGHT_SUMMARY_MARKER", "BETA_RACE_SECRET_MARKER", "UNEXPECTED_BETA_CALL"} {
		var nCnt, fCnt int
		if err := raceDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes containing %s after mid-run Exclude, got %d err=%v", m, nCnt, err)
		}
		if err := raceDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts containing %s after mid-run Exclude, got %d err=%v", m, fCnt, err)
		}
	}
	var alphaSum, gammaSum string
	if err := raceDB.QueryRowContext(ctx, `SELECT summary FROM gv_nodes WHERE kind = 'community' AND label = 'alpha-proj'`).Scan(&alphaSum); err != nil {
		t.Fatalf("lookup alpha-proj community: %v", err)
	}
	if strings.HasPrefix(alphaSum, "[AI] ") {
		t.Fatalf("stale in-flight [AI] summary must be discarded on policy change, got %q", alphaSum)
	}
	if err := raceDB.QueryRowContext(ctx, `SELECT summary FROM gv_nodes WHERE kind = 'community' AND label = 'gamma-proj'`).Scan(&gammaSum); err != nil {
		t.Fatalf("lookup gamma-proj community: %v", err)
	}
	if !strings.Contains(gammaSum, "GAMMA_CONTROL_SUMMARY") {
		t.Fatalf("expected allowed gamma-proj summary to commit, got %q", gammaSum)
	}
	runJSON, _ := json.Marshal(raceRun.Roots)
	if strings.Contains(string(runJSON), "beta-proj") || !strings.Contains(string(runJSON), "alpha-proj") || !strings.Contains(string(runJSON), "gamma-proj") {
		t.Fatalf("returned raceRun.Roots mismatch: %s", runJSON)
	}
	postRaceStats, err := raceStore.GraphStats(ctx)
	if err != nil {
		t.Fatalf("postRaceStats: %v", err)
	}
	postRaceJSON, _ := json.Marshal(postRaceStats)
	if strings.Contains(string(postRaceJSON), "STALE_INFLIGHT_SUMMARY_MARKER") || strings.Contains(string(postRaceJSON), "BETA_RACE_SECRET_MARKER") || strings.Contains(string(postRaceJSON), "beta-proj") {
		t.Fatalf("stale/excluded marker or root leaked in GraphStats after race: %s", postRaceJSON)
	}

	// Next Stage 5 run rebuilds alpha-proj cleanly under post-exclusion policy.
	var postPrompts strings.Builder
	if _, err := raceStore.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:           []string{alphaProj, gammaProj},
		IncludeDisk:     true,
		IncludeSessions: false,
		IncludeOCR:      false,
		SummarizeTopN:   4,
		SummarizeFunc: func(_ context.Context, _, usrP string) (string, error) {
			postPrompts.WriteString(usrP)
			return "POST_EXCLUDE_CLEAN_SUMMARY", nil
		},
	}); err != nil {
		t.Fatalf("post-exclusion RunWorkflowPipeline: %v", err)
	}
	if strings.Contains(postPrompts.String(), "STALE_INFLIGHT_SUMMARY_MARKER") || strings.Contains(postPrompts.String(), "BETA_RACE_SECRET_MARKER") {
		t.Fatalf("stale/excluded marker leaked into post-exclusion summarizer prompt: %s", postPrompts.String())
	}
	cleanPack, err := raceStore.BuildContextPack(ctx, "POST_EXCLUDE_CLEAN_SUMMARY ALPHA_RACE_ALLOWED_MARKER GAMMA_RACE_CONTROL_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil || !strings.Contains(cleanPack.FormattedPrompt, "POST_EXCLUDE_CLEAN_SUMMARY") || !strings.Contains(cleanPack.FormattedPrompt, "GAMMA_RACE_CONTROL_MARKER") {
		t.Fatalf("expected POST_EXCLUDE_CLEAN_SUMMARY and GAMMA_RACE_CONTROL_MARKER in BuildContextPack, pack=%+v err=%v", cleanPack, err)
	}
	cleanStats, err := raceStore.GraphStats(ctx)
	if err != nil {
		t.Fatalf("cleanStats: %v", err)
	}
	cleanStatsJSON, _ := json.Marshal(cleanStats)
	if !strings.Contains(string(cleanStatsJSON), "POST_EXCLUDE_CLEAN_SUMMARY") || strings.Contains(string(cleanStatsJSON), "beta-proj") {
		t.Fatalf("expected clean summary without beta-proj in GraphStats: %s", cleanStatsJSON)
	}
}

func TestStage3EmbedderBatchRaceAndFailedRunRootsRedaction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Subtest A: Multi-batch Stage 3 embedder race where Store.Exclude(secretDir) executes in batch #1.
	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-stage3-race")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	secretDir := filepath.Join(home, "a-secret-stage3")
	allowedDir := filepath.Join(home, "z-allowed-stage3")
	_ = os.MkdirAll(secretDir, 0o700)
	_ = os.MkdirAll(allowedDir, 0o700)
	for i := 0; i < 40; i++ {
		suf := string([]byte{'a' + byte(i/26), 'a' + byte(i%26)}) + ".go"
		_ = os.WriteFile(filepath.Join(secretDir, "sec_"+suf), []byte("package secvat\n// STAGE3_SECRET_BATCH_MARKER satang vat\n"), 0o600)
		_ = os.WriteFile(filepath.Join(allowedDir, "ok_"+suf), []byte("package okvat\n// STAGE3_CONTROL_ALLOWED_MARKER satang vat\n"), 0o600)
	}

	var (
		mu         sync.Mutex
		batchCalls [][]string
	)
	var excludedOnFirst atomic.Bool
	confirmTestPipelineRoots(t, ctx, store, secretDir, allowedDir)
	run, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{secretDir, allowedDir},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			cp := append([]string(nil), texts...)
			mu.Lock()
			batchCalls = append(batchCalls, cp)
			mu.Unlock()
			if excludedOnFirst.CompareAndSwap(false, true) {
				if _, exErr := store.Exclude(secretDir, false); exErr != nil {
					return nil, "", false
				}
			}
			out := make([][]float32, len(texts))
			v := make([]float32, 32)
			v[0] = 1
			for i := range texts {
				out[i] = v
			}
			return out, "mock-stage3", true
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline multi-batch Stage 3 race: %v", err)
	}

	mu.Lock()
	calls := append([][]string(nil), batchCalls...)
	mu.Unlock()
	if len(calls) < 2 {
		t.Fatalf("expected >= 2 Stage 3 embedder batches, got %d", len(calls))
	}
	sawAllowedLater := false
	for bi, batch := range calls[1:] {
		joined := strings.Join(batch, "\n")
		if strings.Contains(joined, "STAGE3_SECRET_BATCH_MARKER") || strings.Contains(joined, "a-secret-stage3") {
			t.Fatalf("post-exclusion Stage 3 batch #%d leaked excluded content: %s", bi+2, joined)
		}
		if strings.Contains(joined, "STAGE3_CONTROL_ALLOWED_MARKER") {
			sawAllowedLater = true
		}
	}
	if !sawAllowedLater {
		t.Fatalf("expected allowed control STAGE3_CONTROL_ALLOWED_MARKER in post-exclusion batches, got %d batches", len(calls))
	}

	runJSON, _ := json.Marshal(run.Roots)
	if strings.Contains(string(runJSON), "a-secret-stage3") || !strings.Contains(string(runJSON), "z-allowed-stage3") {
		t.Fatalf("expected returned run.Roots to omit a-secret-stage3 and keep z-allowed-stage3, got %s", runJSON)
	}

	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"STAGE3_SECRET_BATCH_MARKER", "a-secret-stage3"} {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ? OR path LIKE ? OR label LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%", "%"+m+"%", "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes matching %s after reopen, got %d err=%v", m, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ? OR label LIKE ? OR summary LIKE ?`, "%"+m+"%", "%"+m+"%", "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts matching %s after reopen, got %d err=%v", m, fCnt, err)
		}
	}
	var danglingEdges int
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id NOT IN (SELECT id FROM gv_nodes) OR dst_id NOT IN (SELECT id FROM gv_nodes)`).Scan(&danglingEdges); err != nil || danglingEdges != 0 {
		t.Fatalf("expected 0 dangling gv_edges after Stage 3 commit, got %d err=%v", danglingEdges, err)
	}
	pack, err := reopened.BuildContextPack(ctx, "STAGE3_CONTROL_ALLOWED_MARKER STAGE3_SECRET_BATCH_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil || !strings.Contains(pack.FormattedPrompt, "STAGE3_CONTROL_ALLOWED_MARKER") || strings.Contains(pack.FormattedPrompt, "STAGE3_SECRET_BATCH_MARKER") {
		t.Fatalf("unexpected reopened BuildContextPack result: pack=%+v err=%v", pack, err)
	}
	runs, err := reopened.ListPipelineRuns(ctx, 5)
	if err != nil {
		t.Fatalf("ListPipelineRuns: %v", err)
	}
	runsJSON, _ := json.Marshal(runs)
	if strings.Contains(string(runsJSON), "a-secret-stage3") || !strings.Contains(string(runsJSON), "z-allowed-stage3") {
		t.Fatalf("reopened ListPipelineRuns roots mismatch: %s", runsJSON)
	}

	// Subtest B: finishErr redacts paused roots and omits roots on unreadable policy.
	pauseDir := filepath.Join(tmp, "df-finisherr-pause")
	_ = os.MkdirAll(pauseDir, 0o700)
	pauseStore := NewStore(pauseDir)
	defer func() { _ = pauseStore.Close() }()
	pCtx, pCancel := context.WithCancel(ctx)
	confirmTestPipelineRoots(t, ctx, pauseStore, secretDir, allowedDir)
	pauseRun, pErr := pauseStore.RunWorkflowPipeline(pCtx, PipelineOptions{
		Roots:       []string{secretDir, allowedDir},
		IncludeDisk: true,
		Embedder: func(_ context.Context, _ []string) ([][]float32, string, bool) {
			_, _ = pauseStore.Exclude(secretDir, false)
			pCancel()
			return nil, "", false
		},
	})
	if pErr == nil || pauseRun.Status != "paused" {
		t.Fatalf("expected paused failure run, got status=%q err=%v", pauseRun.Status, pErr)
	}
	pauseJSON, _ := json.Marshal(pauseRun.Roots)
	if strings.Contains(string(pauseJSON), "a-secret-stage3") || !strings.Contains(string(pauseJSON), "z-allowed-stage3") {
		t.Fatalf("finishErr paused run.Roots mismatch: %s", pauseJSON)
	}

	unreadableDir := filepath.Join(tmp, "df-finisherr-unreadable")
	_ = os.MkdirAll(unreadableDir, 0o700)
	unreadableStore := NewStore(unreadableDir)
	defer func() { _ = unreadableStore.Close() }()
	confirmTestPipelineRoots(t, ctx, unreadableStore, secretDir, allowedDir)
	badRun, badErr := unreadableStore.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:       []string{secretDir, allowedDir},
		IncludeDisk: true,
		Embedder: func(_ context.Context, _ []string) ([][]float32, string, bool) {
			_ = os.MkdirAll(unreadableStore.ExcludeFile(), 0o700)
			return nil, "", false
		},
	})
	if badErr == nil || badRun.Status != "failed" || len(badRun.Roots) != 0 {
		t.Fatalf("expected failed run with empty Roots on unreadable exclude.txt, got status=%q roots=%v err=%v", badRun.Status, badRun.Roots, badErr)
	}
}

func TestImportedSessionAndOCRProvenanceAcrossEmbedPersistAndReopen(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-imported-prov")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	secretDir := filepath.Join(home, "client-secret")
	allowedDir := filepath.Join(home, "client-allowed")
	_ = os.MkdirAll(secretDir, 0o700)
	_ = os.MkdirAll(allowedDir, 0o700)

	// Session JSONLs (message text intentionally omits folder path).
	sessDir := filepath.Join(store.SessionsDir(), "claude-code")
	_ = os.MkdirAll(sessDir, 0o700)
	secSessPath := filepath.Join(sessDir, "s_secret.jsonl")
	okSessPath := filepath.Join(sessDir, "s_allowed.jsonl")
	_ = os.WriteFile(secSessPath, []byte(
		`{"source":"claude-code","session":"s_secret","role":"user","cwd":"`+filepath.ToSlash(secretDir)+`","text":"SESSION_SECRET_MARKER satang vat ledger"}`+"\n"+
			`{"source":"claude-code","session":"s_secret","role":"assistant","cwd":"`+filepath.ToSlash(secretDir)+`","text":"VAT 7% confirmed"}`+"\n",
	), 0o600)
	_ = os.WriteFile(okSessPath, []byte(
		`{"source":"claude-code","session":"s_allowed","role":"user","cwd":"`+filepath.ToSlash(allowedDir)+`","text":"SESSION_ALLOWED_MARKER satang vat ledger"}`+"\n"+
			`{"source":"claude-code","session":"s_allowed","role":"assistant","cwd":"`+filepath.ToSlash(allowedDir)+`","text":"VAT 7% confirmed"}`+"\n",
	), 0o600)

	// OCR manifests: secret-only, mixed secret+allowed, and allowed-only.
	_ = os.MkdirAll(store.OCRDir(), 0o700)
	secOCRPath := filepath.Join(store.OCRDir(), "ocr_secret.jsonl")
	mixOCRPath := filepath.Join(store.OCRDir(), "ocr_mixed.jsonl")
	okOCRPath := filepath.Join(store.OCRDir(), "ocr_allowed.jsonl")
	_ = os.WriteFile(secOCRPath, []byte(
		`{"image":"`+filepath.ToSlash(filepath.Join(secretDir, "inv1.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(secretDir, "sec.jsonl"))+`","text":"OCR_SECRET_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(mixOCRPath, []byte(
		`{"image":"`+filepath.ToSlash(filepath.Join(secretDir, "leak.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(secretDir, "mix_sec.jsonl"))+`","text":"OCR_MIXED_SECRET_MARKER vat satang","split":"train"}`+"\n"+
			`{"image":"`+filepath.ToSlash(filepath.Join(allowedDir, "clean.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(allowedDir, "mix_ok.jsonl"))+`","text":"OCR_MIXED_ALLOWED_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(okOCRPath, []byte(
		`{"image":"`+filepath.ToSlash(filepath.Join(allowedDir, "ok.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(allowedDir, "ok.jsonl"))+`","text":"OCR_ALLOWED_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: true,
		IncludeOCR:      true,
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline imported initial: %v", err)
	}

	// Simulate legacy cached session/OCR nodes that retained store cache JSONL paths rather than raw source CWDs/images.
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{
			ID:        "session:legacy:sec",
			Kind:      "session",
			Label:     "Legacy secret session",
			Path:      secSessPath,
			Source:    "claude-code",
			Content:   "LEGACY_SESSION_SECRET_MARKER satang vat",
			Summary:   "legacy session",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("Legacy secret session", "LEGACY_SESSION_SECRET_MARKER satang vat"),
			UpdatedAt: now,
		},
		{
			ID:        "session:legacy:ok",
			Kind:      "session",
			Label:     "Legacy allowed session",
			Path:      okSessPath,
			Source:    "claude-code",
			Content:   "LEGACY_SESSION_ALLOWED_MARKER satang vat",
			Summary:   "legacy session",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("Legacy allowed session", "LEGACY_SESSION_ALLOWED_MARKER satang vat"),
			UpdatedAt: now,
		},
		{
			ID:        "ocr:legacy_mixed",
			Kind:      "ocr",
			Label:     "legacy_mixed.jsonl",
			Path:      mixOCRPath,
			Source:    "ocr",
			Content:   "LEGACY_OCR_MIXED_MARKER satang vat",
			Summary:   "legacy ocr",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("legacy_mixed.jsonl", "LEGACY_OCR_MIXED_MARKER satang vat"),
			UpdatedAt: now,
		},
		{
			ID:        "ocr:legacy_allowed",
			Kind:      "ocr",
			Label:     "legacy_allowed.jsonl",
			Path:      okOCRPath,
			Source:    "ocr",
			Content:   "LEGACY_OCR_ALLOWED_MARKER satang vat",
			Summary:   "legacy ocr",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("legacy_allowed.jsonl", "LEGACY_OCR_ALLOWED_MARKER satang vat"),
			UpdatedAt: now,
		},
	}); err != nil {
		t.Fatalf("flush legacy nodes: %v", err)
	}

	// Phase A: Direct exclude.txt edit suppresses both newly indexed AND legacy cached session/OCR nodes while keeping allowed controls.
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(secretDir), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pack, err := store.BuildContextPack(ctx, "SESSION_SECRET_MARKER SESSION_ALLOWED_MARKER OCR_SECRET_MARKER OCR_MIXED_SECRET_MARKER OCR_ALLOWED_MARKER LEGACY_SESSION_SECRET_MARKER LEGACY_SESSION_ALLOWED_MARKER LEGACY_OCR_MIXED_MARKER LEGACY_OCR_ALLOWED_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("BuildContextPack after direct exclude: %v", err)
	}
	secretMarkers := []string{
		"SESSION_SECRET_MARKER",
		"OCR_SECRET_MARKER",
		"OCR_MIXED_SECRET_MARKER",
		"LEGACY_SESSION_SECRET_MARKER",
		"LEGACY_SESSION_ALLOWED_MARKER",
		"LEGACY_OCR_MIXED_MARKER",
		"LEGACY_OCR_ALLOWED_MARKER",
	}
	allowedMarkers := []string{
		"SESSION_ALLOWED_MARKER",
		"OCR_ALLOWED_MARKER",
	}
	for _, m := range secretMarkers {
		if strings.Contains(pack.FormattedPrompt, m) {
			t.Fatalf("excluded session/OCR marker %s leaked in BuildContextPack: %s", m, pack.FormattedPrompt)
		}
	}
	for _, m := range allowedMarkers {
		if !strings.Contains(pack.FormattedPrompt, m) {
			t.Fatalf("allowed control marker %s missing from BuildContextPack: %s", m, pack.FormattedPrompt)
		}
	}
	stats, err := store.GraphStats(ctx)
	if err != nil {
		t.Fatalf("GraphStats: %v", err)
	}
	statsJSON, _ := json.Marshal(stats)
	if strings.Contains(string(statsJSON), "client-secret") {
		t.Fatalf("GraphStats leaked excluded session/OCR path: %s", statsJSON)
	}

	// Phase B: Store.Exclude + Close + reopen prunes excluded/mixed nodes and re-indexing rebuilds ocr_mixed cleanly.
	if _, err := store.Exclude(secretDir, false); err != nil {
		t.Fatalf("Store.Exclude: %v", err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range secretMarkers {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ?`, "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes for %s after Exclude+reopen, count=%d err=%v", m, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ?`, "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts for %s after Exclude+reopen, count=%d err=%v", m, fCnt, err)
		}
	}
	if _, err := reopened.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: true,
		IncludeOCR:      true,
	}); err != nil {
		t.Fatalf("reopened RunWorkflowPipeline rebuild: %v", err)
	}
	rebuiltPack, err := reopened.BuildContextPack(ctx, "OCR_MIXED_ALLOWED_MARKER OCR_MIXED_SECRET_MARKER SESSION_ALLOWED_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil {
		t.Fatalf("reopened BuildContextPack: %v", err)
	}
	if strings.Contains(rebuiltPack.FormattedPrompt, "OCR_MIXED_SECRET_MARKER") || !strings.Contains(rebuiltPack.FormattedPrompt, "OCR_MIXED_ALLOWED_MARKER") {
		t.Fatalf("unexpected rebuilt mixed OCR pack: %s", rebuiltPack.FormattedPrompt)
	}

	// Phase C: Multi-batch Stage 3 embedder race on imported sessions & OCR manifests.
	raceDir := filepath.Join(tmp, "df-imported-race")
	_ = os.MkdirAll(raceDir, 0o700)
	raceStore := NewStore(raceDir)
	raceSessDir := filepath.Join(raceStore.SessionsDir(), "claude-code")
	_ = os.MkdirAll(raceSessDir, 0o700)
	_ = os.MkdirAll(raceStore.OCRDir(), 0o700)

	older := time.Now().Add(-2 * time.Hour)
	newer := time.Now().Add(-10 * time.Minute)
	for i := 0; i < 40; i++ {
		suf := string([]byte{'a' + byte(i/26), 'a' + byte(i%26)})
		secP := filepath.Join(raceSessDir, "a_sec_"+suf+".jsonl")
		okP := filepath.Join(raceSessDir, "z_ok_"+suf+".jsonl")
		_ = os.WriteFile(secP, []byte(`{"source":"claude-code","session":"sec_`+suf+`","role":"user","cwd":"`+filepath.ToSlash(secretDir)+`","text":"RACE_SESS_SECRET_MARKER vat satang"}`+"\n"), 0o600)
		_ = os.WriteFile(okP, []byte(`{"source":"claude-code","session":"ok_`+suf+`","role":"user","cwd":"`+filepath.ToSlash(allowedDir)+`","text":"RACE_SESS_ALLOWED_MARKER vat satang"}`+"\n"), 0o600)
		_ = os.Chtimes(secP, newer, newer)
		_ = os.Chtimes(okP, older, older)
	}
	_ = os.WriteFile(filepath.Join(raceStore.OCRDir(), "race_sec.jsonl"), []byte(`{"image":"`+filepath.ToSlash(filepath.Join(secretDir, "r.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(secretDir, "race_sec.jsonl"))+`","text":"RACE_OCR_SECRET_MARKER vat","split":"train"}`+"\n"), 0o600)
	_ = os.WriteFile(filepath.Join(raceStore.OCRDir(), "race_ok.jsonl"), []byte(`{"image":"`+filepath.ToSlash(filepath.Join(allowedDir, "r.png"))+`","source_path":"`+filepath.ToSlash(filepath.Join(allowedDir, "race_ok.jsonl"))+`","text":"RACE_OCR_ALLOWED_MARKER vat","split":"train"}`+"\n"), 0o600)

	var (
		rmu         sync.Mutex
		raceBatches [][]string
	)
	var didExclude atomic.Bool
	if _, err := raceStore.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: true,
		IncludeOCR:      true,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			cp := append([]string(nil), texts...)
			rmu.Lock()
			raceBatches = append(raceBatches, cp)
			rmu.Unlock()
			if didExclude.CompareAndSwap(false, true) {
				if _, exErr := raceStore.Exclude(secretDir, false); exErr != nil {
					return nil, "", false
				}
			}
			vecs := make([][]float32, len(texts))
			v := make([]float32, 32)
			v[0] = 1
			for i := range texts {
				vecs[i] = v
			}
			return vecs, "mock-imported-race", true
		},
	}); err != nil {
		t.Fatalf("RunWorkflowPipeline imported Stage 3 race: %v", err)
	}
	if len(raceBatches) < 2 {
		t.Fatalf("expected >=2 Stage 3 batches on imported data, got %d", len(raceBatches))
	}
	sawAllowed := false
	for bi, batch := range raceBatches[1:] {
		joined := strings.Join(batch, "\n")
		if strings.Contains(joined, "RACE_SESS_SECRET_MARKER") || strings.Contains(joined, "RACE_OCR_SECRET_MARKER") {
			t.Fatalf("post-exclusion Stage 3 batch #%d sent excluded session/OCR text: %s", bi+2, joined)
		}
		if strings.Contains(joined, "RACE_SESS_ALLOWED_MARKER") {
			sawAllowed = true
		}
	}
	if !sawAllowed {
		t.Fatalf("expected allowed session evidence in post-exclusion Stage 3 batches")
	}
	_ = raceStore.Close()

	reopenedRace := NewStore(raceDir)
	defer func() { _ = reopenedRace.Close() }()
	rrDB, err := reopenedRace.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"RACE_SESS_SECRET_MARKER", "RACE_OCR_SECRET_MARKER"} {
		var nCnt, fCnt int
		if err := rrDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ?`, "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes for %s after reopen, count=%d err=%v", m, nCnt, err)
		}
		if err := rrDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ?`, "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts for %s after reopen, count=%d err=%v", m, fCnt, err)
		}
	}
	rrPack, err := reopenedRace.BuildContextPack(ctx, "RACE_SESS_ALLOWED_MARKER RACE_OCR_ALLOWED_MARKER RACE_SESS_SECRET_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil || !strings.Contains(rrPack.FormattedPrompt, "RACE_SESS_ALLOWED_MARKER") || !strings.Contains(rrPack.FormattedPrompt, "RACE_OCR_ALLOWED_MARKER") || strings.Contains(rrPack.FormattedPrompt, "RACE_SESS_SECRET_MARKER") {
		t.Fatalf("unexpected reopened race BuildContextPack: pack=%+v err=%v", rrPack, err)
	}
}

func TestCrossInstanceStoreHandlesCoordinateCommitAndExclude(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-two-handles")
	_ = os.MkdirAll(storeDir, 0o700)

	writer := NewStore(storeDir)
	excluder := NewStore(storeDir)

	home := filepath.Join(tmp, "home")
	secretDir1 := filepath.Join(home, "a-cross-secret1")
	secretDir2 := filepath.Join(home, "b-cross-secret2")
	allowedDir := filepath.Join(home, "z-cross-allowed")
	_ = os.MkdirAll(secretDir1, 0o700)
	_ = os.MkdirAll(secretDir2, 0o700)
	_ = os.MkdirAll(allowedDir, 0o700)
	for i := 0; i < 25; i++ {
		suf := string([]byte{'a' + byte(i/26), 'a' + byte(i%26)}) + ".go"
		_ = os.WriteFile(filepath.Join(secretDir1, "s1_"+suf), []byte("package s1\n// CROSS_SECRET1_MARKER satang\n"), 0o600)
		_ = os.WriteFile(filepath.Join(secretDir2, "s2_"+suf), []byte("package s2\n// CROSS_SECRET2_MARKER satang\n"), 0o600)
		_ = os.WriteFile(filepath.Join(allowedDir, "ok_"+suf), []byte("package ok\n// CROSS_HANDLE_ALLOWED_MARKER satang\n"), 0o600)
	}

	var didExclude1 atomic.Bool
	confirmTestPipelineRoots(t, ctx, writer, secretDir1, secretDir2, allowedDir)
	if _, err := writer.RunWorkflowPipeline(ctx, PipelineOptions{
		Roots:              []string{secretDir1, secretDir2, allowedDir},
		IncludeDisk:        true,
		IncludeSessions:    false,
		IncludeOCR:         false,
		BuildSemanticLinks: true,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			// Mutate exclusions via a separate Store handle mid-Stage-3.
			if didExclude1.CompareAndSwap(false, true) {
				if _, exErr := excluder.Exclude(secretDir1, false); exErr != nil {
					return nil, "", false
				}
			}
			vecs := make([][]float32, len(texts))
			v := make([]float32, 32)
			v[0] = 1
			for i := range texts {
				vecs[i] = v
			}
			return vecs, "mock-cross", true
		},
	}); err != nil {
		t.Fatalf("writer RunWorkflowPipeline #1: %v", err)
	}

	// Concurrent commit vs excluder.Exclude(secretDir2, false) across the two independent handles.
	var (
		wg       sync.WaitGroup
		writeErr error
		exclErr  error
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		_ = os.WriteFile(filepath.Join(allowedDir, "extra.go"), []byte("package ok\n// CROSS_HANDLE_ALLOWED_MARKER extra satang\n"), 0o600)
		_, writeErr = writer.RunWorkflowPipeline(ctx, PipelineOptions{
			Roots:              []string{secretDir2, allowedDir},
			IncludeDisk:        true,
			IncludeSessions:    false,
			IncludeOCR:         false,
			BuildSemanticLinks: true,
		})
	}()
	go func() {
		defer wg.Done()
		_, exclErr = excluder.Exclude(secretDir2, false)
	}()
	wg.Wait()
	if writeErr != nil || exclErr != nil {
		t.Fatalf("concurrent cross-handle errors: writeErr=%v exclErr=%v", writeErr, exclErr)
	}
	_ = writer.Close()
	_ = excluder.Close()

	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []string{"CROSS_SECRET1_MARKER", "CROSS_SECRET2_MARKER", "a-cross-secret1", "b-cross-secret2"} {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ? OR path LIKE ? OR label LIKE ?`, "%"+m+"%", "%"+m+"%", "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes matching %s across handles+reopen, got %d err=%v", m, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ? OR label LIKE ?`, "%"+m+"%", "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts matching %s across handles+reopen, got %d err=%v", m, fCnt, err)
		}
	}
	var dangling int
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id NOT IN (SELECT id FROM gv_nodes) OR dst_id NOT IN (SELECT id FROM gv_nodes)`).Scan(&dangling); err != nil || dangling != 0 {
		t.Fatalf("expected 0 dangling edges across handles+reopen, got %d err=%v", dangling, err)
	}
	pack, err := reopened.BuildContextPack(ctx, "CROSS_HANDLE_ALLOWED_MARKER CROSS_SECRET1_MARKER CROSS_SECRET2_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 1})
	if err != nil || !strings.Contains(pack.FormattedPrompt, "CROSS_HANDLE_ALLOWED_MARKER") || strings.Contains(pack.FormattedPrompt, "CROSS_SECRET1_MARKER") || strings.Contains(pack.FormattedPrompt, "CROSS_SECRET2_MARKER") {
		t.Fatalf("unexpected cross-handle BuildContextPack: pack=%+v err=%v", pack, err)
	}
}

func TestAddOCRManifestProvenanceAndMutableCacheInvalidation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-addocr-prov")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	// Part 1: Real AddOCR manifest inside excluded dir with images in shared allowed dir + allowed neighbor + legacy row missing source_path.
	sharedImgDir := filepath.Join(tmp, "shared-ocr-images")
	excludedManDir := filepath.Join(tmp, "excluded-ocr-manifests")
	allowedManDir := filepath.Join(tmp, "allowed-ocr-manifests")
	_ = os.MkdirAll(sharedImgDir, 0o700)
	_ = os.MkdirAll(excludedManDir, 0o700)
	_ = os.MkdirAll(allowedManDir, 0o700)

	secImg := filepath.Join(sharedImgDir, "sec_img.png")
	okImg := filepath.Join(sharedImgDir, "ok_img.png")
	_ = os.WriteFile(secImg, []byte("png"), 0o600)
	_ = os.WriteFile(okImg, []byte("png"), 0o600)

	secMan := filepath.Join(excludedManDir, "sec.jsonl")
	okMan := filepath.Join(allowedManDir, "ok.jsonl")
	_ = os.WriteFile(secMan, []byte(`{"image":"`+filepath.ToSlash(secImg)+`","text":"ADDOCR_EXCLUDED_MAN_MARKER vat satang ledger"}`+"\n"), 0o600)
	_ = os.WriteFile(okMan, []byte(`{"image":"`+filepath.ToSlash(okImg)+`","text":"ADDOCR_ALLOWED_MAN_MARKER vat satang ledger"}`+"\n"), 0o600)

	secRes, err := store.AddOCR(excludedManDir)
	if err != nil || secRes.Total != 1 {
		t.Fatalf("AddOCR excludedManDir = (%+v, %v)", secRes, err)
	}
	okRes, err := store.AddOCR(allowedManDir)
	if err != nil || okRes.Total != 1 {
		t.Fatalf("AddOCR allowedManDir = (%+v, %v)", okRes, err)
	}
	secCacheBytes, err := os.ReadFile(secRes.OutputFile)
	if err != nil || !strings.Contains(string(secCacheBytes), `"source_path"`) {
		t.Fatalf("expected persisted source_path in AddOCR output (%v): %s", err, secCacheBytes)
	}
	okCacheBytes, err := os.ReadFile(okRes.OutputFile)
	if err != nil || !strings.Contains(string(okCacheBytes), `"source_path"`) {
		t.Fatalf("expected persisted source_path in allowed AddOCR output (%v): %s", err, okCacheBytes)
	}

	// Simulate an already-imported legacy OCR row lacking originating manifest provenance.
	oldImportPath := filepath.Join(store.OCRDir(), "old_import.jsonl")
	_ = os.WriteFile(oldImportPath, []byte(`{"image":"`+filepath.ToSlash(okImg)+`","text":"ALREADY_IMPORTED_NO_MAN_MARKER vat satang","source":".","split":"train"}`+"\n"), 0o600)

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		t.Fatalf("initial AddOCR pipeline: %v", err)
	}

	// Exclude ONLY the manifest directory via direct exclude.txt edit (sharedImgDir stays allowed).
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(excludedManDir), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	pack1, err := store.BuildContextPack(ctx, "ADDOCR_ALLOWED_MAN_MARKER ADDOCR_EXCLUDED_MAN_MARKER ALREADY_IMPORTED_NO_MAN_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("BuildContextPack after manifest exclusion: %v", err)
	}
	if !strings.Contains(pack1.FormattedPrompt, "ADDOCR_ALLOWED_MAN_MARKER") {
		t.Fatalf("expected ADDOCR_ALLOWED_MAN_MARKER in BuildContextPack: %s", pack1.FormattedPrompt)
	}
	for _, leak := range []string{"ADDOCR_EXCLUDED_MAN_MARKER", "ALREADY_IMPORTED_NO_MAN_MARKER"} {
		if strings.Contains(pack1.FormattedPrompt, leak) {
			t.Fatalf("%s leaked into BuildContextPack despite excluded/unverified manifest provenance: %s", leak, pack1.FormattedPrompt)
		}
	}

	ds, err := store.BuildRoleDataset(ctx, "ocr_specialist")
	if err != nil {
		t.Fatalf("BuildRoleDataset(ocr_specialist): %v", err)
	}
	trBytes, _ := os.ReadFile(ds.TrainFile)
	vaBytes, _ := os.ReadFile(ds.ValidFile)
	allDS := string(trBytes) + string(vaBytes)
	if !strings.Contains(allDS, "ADDOCR_ALLOWED_MAN_MARKER") {
		t.Fatalf("expected ADDOCR_ALLOWED_MAN_MARKER in ocr_specialist dataset")
	}
	for _, leak := range []string{"ADDOCR_EXCLUDED_MAN_MARKER", "ALREADY_IMPORTED_NO_MAN_MARKER"} {
		if strings.Contains(allDS, leak) {
			t.Fatalf("%s leaked into ocr_specialist dataset", leak)
		}
	}

	if _, err := store.Exclude(excludedManDir, false); err != nil {
		t.Fatalf("Store.Exclude(excludedManDir): %v", err)
	}
	_ = store.Close()

	reopened := NewStore(storeDir)
	rDB, err := reopened.openGraphDB()
	if err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}
	for _, leak := range []string{"ADDOCR_EXCLUDED_MAN_MARKER", "ALREADY_IMPORTED_NO_MAN_MARKER"} {
		var nCnt, fCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ?`, "%"+leak+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			_ = reopened.Close()
			t.Fatalf("expected 0 gv_nodes for %s after Exclude+reopen, got %d err=%v", leak, nCnt, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ?`, "%"+leak+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			_ = reopened.Close()
			t.Fatalf("expected 0 gv_fts for %s after Exclude+reopen, got %d err=%v", leak, fCnt, err)
		}
	}
	newExclSub := filepath.Join(excludedManDir, "nested-new-drop")
	_ = os.MkdirAll(newExclSub, 0o700)
	_ = os.WriteFile(filepath.Join(newExclSub, "new.jsonl"), []byte(`{"image":"`+filepath.ToSlash(okImg)+`","text":"NEW_EXCLUDED_MAN_TEXT"}`+"\n"), 0o600)
	if _, err := reopened.AddOCR(newExclSub); err == nil {
		_ = reopened.Close()
		t.Fatalf("expected AddOCR inside excluded subtree to fail")
	}
	if _, statErr := os.Stat(filepath.Join(reopened.OCRDir(), "nested-new-drop.jsonl")); !os.IsNotExist(statErr) {
		_ = reopened.Close()
		t.Fatalf("excluded AddOCR should not write output file, stat err=%v", statErr)
	}

	// Part 2: Mutable cache replacement & empty/malformed JSONL invalidation across retrieval, embedding & reopen.
	if _, err := reopened.Save("claude-code", "s_cwdless", []ParsedMessage{
		{Role: "user", Text: "CWDLESS_STALE_V1_MARKER vat satang"},
		{Role: "assistant", Text: "stale v1 acknowledgement vat satang"},
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("Save CWDless v1: %v", err)
	}
	if _, err := reopened.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: true,
		IncludeOCR:      false,
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("RunWorkflowPipeline CWDless v1: %v", err)
	}

	mutSessPath := filepath.Join(reopened.SessionsDir(), "claude-code", "s_mut.jsonl")
	emptyOCRPath := filepath.Join(reopened.OCRDir(), "empty.jsonl")
	malOCRPath := filepath.Join(reopened.OCRDir(), "malformed.jsonl")
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, rDB, []GraphNode{
		{
			ID:        "session:legacy:s_mut",
			Kind:      "session",
			Label:     "Legacy replaced session",
			Path:      mutSessPath,
			Source:    "claude-code",
			Content:   "STALE_REPLACED_SESS_MARKER vat satang",
			Summary:   "legacy replaced session",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("Legacy replaced session", "STALE_REPLACED_SESS_MARKER vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        "ocr:empty_stale",
			Kind:      "ocr",
			Label:     "empty.jsonl",
			Path:      emptyOCRPath,
			Source:    "ocr",
			Content:   "STALE_EMPTY_OCR_MARKER vat satang",
			Summary:   "stale empty ocr",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("empty.jsonl", "STALE_EMPTY_OCR_MARKER vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        "ocr:malformed_stale",
			Kind:      "ocr",
			Label:     "malformed.jsonl",
			Path:      malOCRPath,
			Source:    "ocr",
			Content:   "STALE_MALFORMED_OCR_MARKER vat satang",
			Summary:   "stale malformed ocr",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("malformed.jsonl", "STALE_MALFORMED_OCR_MARKER vat satang"),
			UpdatedAt: now,
		},
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("flush mutable cache legacy nodes: %v", err)
	}

	// Replace cache files on disk with clean/empty/malformed content.
	if _, err := reopened.Save("claude-code", "s_mut", []ParsedMessage{
		{Role: "user", Text: "REPLACED_ALLOWED_SESS_MARKER vat satang", CWD: &allowedManDir},
		{Role: "assistant", Text: "replaced session allowed response vat satang", CWD: &allowedManDir},
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("Save s_mut replacement: %v", err)
	}
	if _, err := reopened.Save("claude-code", "s_cwdless", []ParsedMessage{
		{Role: "user", Text: "CWDLESS_FRESH_V2_MARKER vat satang"},
		{Role: "assistant", Text: "fresh v2 allowed response vat satang"},
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("Save s_cwdless v2: %v", err)
	}
	if err := os.WriteFile(emptyOCRPath, []byte(""), 0o600); err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}
	if err := os.WriteFile(malOCRPath, []byte("{broken\n"), 0o600); err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}

	pack2, err := reopened.BuildContextPack(ctx, "CWDLESS_STALE_V1_MARKER STALE_REPLACED_SESS_MARKER STALE_EMPTY_OCR_MARKER STALE_MALFORMED_OCR_MARKER ADDOCR_ALLOWED_MAN_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		_ = reopened.Close()
		t.Fatalf("BuildContextPack after mutable cache overwrite: %v", err)
	}
	staleMarkers := []string{
		"CWDLESS_STALE_V1_MARKER",
		"STALE_REPLACED_SESS_MARKER",
		"STALE_EMPTY_OCR_MARKER",
		"STALE_MALFORMED_OCR_MARKER",
	}
	for _, m := range staleMarkers {
		if strings.Contains(pack2.FormattedPrompt, m) {
			_ = reopened.Close()
			t.Fatalf("stale cache marker %s leaked in BuildContextPack: %s", m, pack2.FormattedPrompt)
		}
	}
	if !strings.Contains(pack2.FormattedPrompt, "ADDOCR_ALLOWED_MAN_MARKER") {
		_ = reopened.Close()
		t.Fatalf("expected ADDOCR_ALLOWED_MAN_MARKER control in BuildContextPack: %s", pack2.FormattedPrompt)
	}

	var embeddedTexts []string
	if _, err := reopened.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: true,
		IncludeOCR:      true,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			embeddedTexts = append(embeddedTexts, texts...)
			vecs := make([][]float32, len(texts))
			v := make([]float32, 32)
			v[0] = 1
			for i := range texts {
				vecs[i] = v
			}
			return vecs, "mock-mut-cache", true
		},
	}); err != nil {
		_ = reopened.Close()
		t.Fatalf("RunWorkflowPipeline mutable cache rebuild: %v", err)
	}
	joinedEmbedded := strings.Join(embeddedTexts, "\n")
	for _, m := range staleMarkers {
		if strings.Contains(joinedEmbedded, m) {
			_ = reopened.Close()
			t.Fatalf("stale marker %s was sent to Embedder: %s", m, joinedEmbedded)
		}
	}
	for _, want := range []string{"REPLACED_ALLOWED_SESS_MARKER", "CWDLESS_FRESH_V2_MARKER", "ADDOCR_ALLOWED_MAN_MARKER"} {
		if !strings.Contains(joinedEmbedded, want) {
			_ = reopened.Close()
			t.Fatalf("expected %s to be sent to Embedder, got: %s", want, joinedEmbedded)
		}
	}
	_ = reopened.Close()

	reopened2 := NewStore(storeDir)
	defer func() { _ = reopened2.Close() }()
	rDB2, err := reopened2.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range staleMarkers {
		var nCnt, fCnt int
		if err := rDB2.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE ?`, "%"+m+"%").Scan(&nCnt); err != nil || nCnt != 0 {
			t.Fatalf("expected 0 gv_nodes for %s after rebuild+reopen, got %d err=%v", m, nCnt, err)
		}
		if err := rDB2.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE ?`, "%"+m+"%").Scan(&fCnt); err != nil || fCnt != 0 {
			t.Fatalf("expected 0 gv_fts for %s after rebuild+reopen, got %d err=%v", m, fCnt, err)
		}
	}
	pack3, err := reopened2.BuildContextPack(ctx, "REPLACED_ALLOWED_SESS_MARKER CWDLESS_FRESH_V2_MARKER ADDOCR_ALLOWED_MAN_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("reopened2 BuildContextPack: %v", err)
	}
	for _, want := range []string{"REPLACED_ALLOWED_SESS_MARKER", "CWDLESS_FRESH_V2_MARKER", "ADDOCR_ALLOWED_MAN_MARKER"} {
		if !strings.Contains(pack3.FormattedPrompt, want) {
			t.Fatalf("expected allowed control %s in reopened2 BuildContextPack: %s", want, pack3.FormattedPrompt)
		}
	}

	// Part 3: Mixed OCR rows indexed when exclude.txt was initially empty must retain unknown-provenance taint.
	mixStoreDir := filepath.Join(tmp, "df-mixed-unknown")
	_ = os.MkdirAll(mixStoreDir, 0o700)
	mixStore := NewStore(mixStoreDir)
	_ = os.MkdirAll(mixStore.OCRDir(), 0o700)

	unrelatedDir := filepath.Join(tmp, "unrelated-excluded")
	_ = os.MkdirAll(unrelatedDir, 0o700)

	mixedPath := filepath.Join(mixStore.OCRDir(), "ocr_mixed_unknown.jsonl")
	_ = os.WriteFile(mixedPath, []byte(
		`{"image":"`+filepath.ToSlash(okImg)+`","source_path":"`+filepath.ToSlash(okMan)+`","text":"MIXED_KNOWN_ALLOWED_MARKER vat satang","split":"train"}`+"\n"+
			`{"image":"","text":"MIXED_UNKNOWN_PROV_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)

	if _, err := mixStore.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = mixStore.Close()
		t.Fatalf("mixStore initial RunWorkflowPipeline: %v", err)
	}

	if err := atomicWriteFile(mixStore.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(unrelatedDir), "\n")+"\n"), 0o600); err != nil {
		_ = mixStore.Close()
		t.Fatal(err)
	}
	mixPack1, err := mixStore.BuildContextPack(ctx, "MIXED_UNKNOWN_PROV_MARKER MIXED_KNOWN_ALLOWED_MARKER vat satang", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		_ = mixStore.Close()
		t.Fatalf("mixStore BuildContextPack: %v", err)
	}
	if strings.Contains(mixPack1.FormattedPrompt, "MIXED_UNKNOWN_PROV_MARKER") {
		_ = mixStore.Close()
		t.Fatalf("MIXED_UNKNOWN_PROV_MARKER leaked into BuildContextPack: %s", mixPack1.FormattedPrompt)
	}

	var mixEmbedded []string
	if _, err := mixStore.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
		Embedder: func(_ context.Context, texts []string) ([][]float32, string, bool) {
			mixEmbedded = append(mixEmbedded, texts...)
			vecs := make([][]float32, len(texts))
			v := make([]float32, 32)
			v[0] = 1
			for i := range texts {
				vecs[i] = v
			}
			return vecs, "mock-mixed-unknown", true
		},
	}); err != nil {
		_ = mixStore.Close()
		t.Fatalf("mixStore rebuild RunWorkflowPipeline: %v", err)
	}
	joinedMixEmb := strings.Join(mixEmbedded, "\n")
	if strings.Contains(joinedMixEmb, "MIXED_UNKNOWN_PROV_MARKER") || !strings.Contains(joinedMixEmb, "MIXED_KNOWN_ALLOWED_MARKER") {
		_ = mixStore.Close()
		t.Fatalf("unexpected mixStore Embedder inputs: %s", joinedMixEmb)
	}

	if _, err := mixStore.Exclude(unrelatedDir, false); err != nil {
		_ = mixStore.Close()
		t.Fatalf("mixStore Exclude(unrelatedDir): %v", err)
	}
	_ = mixStore.Close()

	reopenedMix := NewStore(mixStoreDir)
	defer func() { _ = reopenedMix.Close() }()
	mDB, err := reopenedMix.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var mNodes, mFTS int
	if err := mDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%MIXED_UNKNOWN_PROV_MARKER%'`).Scan(&mNodes); err != nil || mNodes != 0 {
		t.Fatalf("expected 0 gv_nodes for MIXED_UNKNOWN_PROV_MARKER after reopen, got %d err=%v", mNodes, err)
	}
	if err := mDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE '%MIXED_UNKNOWN_PROV_MARKER%'`).Scan(&mFTS); err != nil || mFTS != 0 {
		t.Fatalf("expected 0 gv_fts for MIXED_UNKNOWN_PROV_MARKER after reopen, got %d err=%v", mFTS, err)
	}
	mixPack2, err := reopenedMix.BuildContextPack(ctx, "MIXED_KNOWN_ALLOWED_MARKER MIXED_UNKNOWN_PROV_MARKER vat satang", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("reopenedMix BuildContextPack: %v", err)
	}
	if strings.Contains(mixPack2.FormattedPrompt, "MIXED_UNKNOWN_PROV_MARKER") || !strings.Contains(mixPack2.FormattedPrompt, "MIXED_KNOWN_ALLOWED_MARKER") {
		t.Fatalf("unexpected reopenedMix BuildContextPack: %s", mixPack2.FormattedPrompt)
	}
}

func TestLegacyParentFormatOCRAndObsoleteReconciliation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-legacy-ocr")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	sharedImgDir := filepath.Join(tmp, "shared-images")
	excludedManDir := filepath.Join(tmp, "excluded-manifest-dir")
	allowedManDir := filepath.Join(tmp, "allowed-neighbor-dir")
	_ = os.MkdirAll(sharedImgDir, 0o700)
	_ = os.MkdirAll(excludedManDir, 0o700)
	_ = os.MkdirAll(allowedManDir, 0o700)

	parentImg := filepath.Join(sharedImgDir, "parent_img.png")
	neighborImg := filepath.Join(sharedImgDir, "neighbor_img.png")
	filteredImg := filepath.Join(sharedImgDir, "filtered_img.png")
	absSrcImg := filepath.Join(sharedImgDir, "abs_src_img.png")
	for _, p := range []string{parentImg, neighborImg, filteredImg, absSrcImg} {
		_ = os.WriteFile(p, []byte("png"), 0o600)
	}

	// Neighbor allowed OCR dataset via real AddOCR.
	_ = os.WriteFile(filepath.Join(allowedManDir, "neighbor.jsonl"), []byte(
		`{"image":"`+filepath.ToSlash(neighborImg)+`","text":"NEIGHBOR_ALLOWED_OCR_MARKER vat satang"}`+"\n",
	), 0o600)
	if _, err := store.AddOCR(allowedManDir); err != nil {
		t.Fatalf("AddOCR allowed neighbor: %v", err)
	}

	// Filtered-empty candidate: indexed while exclude.txt is empty, later excluded via source_path.
	filteredOCRFile := filepath.Join(store.OCRDir(), "filtered_empty.jsonl")
	_ = os.WriteFile(filteredOCRFile, []byte(
		`{"image":"`+filepath.ToSlash(filteredImg)+`","source_path":"`+filepath.ToSlash(filepath.Join(excludedManDir, "secret.jsonl"))+`","text":"NOW_EMPTY_FILTERED_OCR_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)

	// Absolute source field candidate: image & source_path allowed, but source carries an absolute excluded path.
	absSourcePath := filepath.Join(excludedManDir, "origin_dir", "man.jsonl")
	absSrcOCRFile := filepath.Join(store.OCRDir(), "abs_source_field.jsonl")
	_ = os.WriteFile(absSrcOCRFile, []byte(
		`{"image":"`+filepath.ToSlash(absSrcImg)+`","source_path":"`+filepath.ToSlash(filepath.Join(allowedManDir, "ok.jsonl"))+`","source":"`+filepath.ToSlash(absSourcePath)+`","text":"ABS_SOURCE_PROVENANCE_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		t.Fatalf("initial RunWorkflowPipeline: %v", err)
	}

	// Verify absolute `source` path was retained in gv_nodes.path.
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	absSrcNodeID := "ocr:" + CleanName("abs_source_field.jsonl")
	var absNodePath string
	if err := db.QueryRowContext(ctx, `SELECT path FROM gv_nodes WHERE id = ?`, absSrcNodeID).Scan(&absNodePath); err != nil {
		t.Fatalf("lookup abs_source node: %v", err)
	}
	if !strings.Contains(absNodePath, filepath.Clean(absSourcePath)) {
		t.Fatalf("expected retained absolute source path %q in gv_nodes.path=%q", filepath.Clean(absSourcePath), absNodePath)
	}

	// Insert actual e4573f83 parent-format image-only OCR node (Path = allowed image path only, SHA256 = "").
	parentOCRFile := filepath.Join(store.OCRDir(), "parent_legacy.jsonl")
	_ = os.WriteFile(parentOCRFile, []byte(
		`{"image":"`+filepath.ToSlash(parentImg)+`","text":"PARENT_FORMAT_IMAGE_ONLY_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)
	parentNodeID := "ocr:" + CleanName("parent_legacy.jsonl")
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{
			ID:        parentNodeID,
			Kind:      "ocr",
			Label:     "parent_legacy.jsonl",
			Path:      filepath.Clean(parentImg),
			Source:    "ocr",
			Content:   "PARENT_FORMAT_IMAGE_ONLY_LEAK vat satang",
			Summary:   "legacy parent-format image-only OCR",
			MTime:     time.Now().Unix(),
			TokenEst:  8,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("parent_legacy.jsonl", "PARENT_FORMAT_IMAGE_ONLY_LEAK vat satang"),
			UpdatedAt: now,
		},
	}); err != nil {
		t.Fatalf("flush parent-format legacy OCR node: %v", err)
	}
	if err := flushEdgesBatch(ctx, db, []GraphEdge{
		{SrcID: parentNodeID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("flush parent-format legacy OCR edge: %v", err)
	}

	// Also simulate a 5c44ea44-format mixed OCR node: valid bare file-sha256 digest matching on-disk
	// JSONL, allowed image+source_path in Path, but omitting row 1's excluded absolute `source` field.
	mixed5cFile := filepath.Join(store.OCRDir(), "mixed_5c44ea44.jsonl")
	mixed5cAllowedImg1 := filepath.Join(sharedImgDir, "mix5c_excl_src.png")
	mixed5cAllowedImg2 := filepath.Join(sharedImgDir, "mix5c_ok.png")
	_ = os.WriteFile(mixed5cAllowedImg1, []byte("png"), 0o600)
	_ = os.WriteFile(mixed5cAllowedImg2, []byte("png"), 0o600)
	mixed5cSrcPath := filepath.Join(allowedManDir, "mixed5c.jsonl")
	mixed5cExclSrc := filepath.Join(excludedManDir, "5c44ea44_hidden_origin", "man.jsonl")
	if err := os.WriteFile(mixed5cFile, []byte(
		`{"image":"`+filepath.ToSlash(mixed5cAllowedImg1)+`","source_path":"`+filepath.ToSlash(mixed5cSrcPath)+`","source":"`+filepath.ToSlash(mixed5cExclSrc)+`","text":"MIXED_5C44_EXCLUDED_SOURCE_LEAK vat satang","split":"train"}`+"\n"+
			`{"image":"`+filepath.ToSlash(mixed5cAllowedImg2)+`","source_path":"`+filepath.ToSlash(mixed5cSrcPath)+`","source":".","text":"MIXED_5C44_ALLOWED_ROW_MARKER vat satang","split":"train"}`+"\n",
	), 0o600); err != nil {
		t.Fatal(err)
	}
	meta5c, err := streamStrictJSONL(mixed5cFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		t.Fatalf("stream mixed_5c44ea44.jsonl: %v", err)
	}
	mixed5cNodeID := "ocr:" + CleanName("mixed_5c44ea44.jsonl")
	mixed5cOldPaths := []string{
		filepath.Clean(mixed5cSrcPath),
		filepath.Clean(mixed5cAllowedImg1),
		filepath.Clean(mixed5cAllowedImg2),
	}
	mixed5cContent := "MIXED_5C44_EXCLUDED_SOURCE_LEAK vat satang\nMIXED_5C44_ALLOWED_ROW_MARKER vat satang"
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{
			ID:        mixed5cNodeID,
			Kind:      "ocr",
			Label:     "mixed_5c44ea44.jsonl",
			Path:      strings.Join(mixed5cOldPaths, "\n"),
			Source:    "ocr",
			Content:   mixed5cContent,
			Summary:   "OCR dataset mixed_5c44ea44.jsonl: 2 pairs (train=2, test=0)",
			MTime:     meta5c.mtime,
			Size:      meta5c.size,
			SHA256:    meta5c.sha256,
			TokenEst:  16,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("mixed_5c44ea44.jsonl", mixed5cContent),
			UpdatedAt: now,
		},
	}); err != nil {
		t.Fatalf("flush 5c44ea44 mixed OCR node: %v", err)
	}
	if err := flushEdgesBatch(ctx, db, []GraphEdge{
		{SrcID: mixed5cNodeID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
	}); err != nil {
		t.Fatalf("flush 5c44ea44 mixed OCR edge: %v", err)
	}

	// Before rebuild: direct exclude.txt edit hides parent-format, 5c44ea44-format mixed, filtered-empty, and abs-source OCR while keeping allowed neighbor.
	if err := atomicWriteFile(store.ExcludeFile(), []byte(strings.Join(canonicalFolderForms(excludedManDir), "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	packBefore, err := store.BuildContextPack(ctx, "PARENT_FORMAT_IMAGE_ONLY_LEAK MIXED_5C44_EXCLUDED_SOURCE_LEAK NOW_EMPTY_FILTERED_OCR_MARKER ABS_SOURCE_PROVENANCE_LEAK NEIGHBOR_ALLOWED_OCR_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("BuildContextPack before rebuild: %v", err)
	}
	for _, leak := range []string{"PARENT_FORMAT_IMAGE_ONLY_LEAK", "MIXED_5C44_EXCLUDED_SOURCE_LEAK", "NOW_EMPTY_FILTERED_OCR_MARKER", "ABS_SOURCE_PROVENANCE_LEAK"} {
		if strings.Contains(packBefore.FormattedPrompt, leak) {
			t.Fatalf("%s leaked in BuildContextPack before rebuild: %s", leak, packBefore.FormattedPrompt)
		}
	}
	if !strings.Contains(packBefore.FormattedPrompt, "NEIGHBOR_ALLOWED_OCR_MARKER") {
		t.Fatalf("expected NEIGHBOR_ALLOWED_OCR_MARKER in BuildContextPack before rebuild: %s", packBefore.FormattedPrompt)
	}
	statsBefore, err := store.GraphStats(ctx)
	if err != nil {
		t.Fatalf("GraphStats before rebuild: %v", err)
	}
	statsBeforeJSON, _ := json.Marshal(statsBefore)
	for _, leak := range []string{"parent_legacy", "mixed_5c44ea44", "filtered_empty", "abs_source_field", filepath.Base(excludedManDir)} {
		if strings.Contains(string(statsBeforeJSON), leak) {
			t.Fatalf("%s leaked in GraphStats before rebuild: %s", leak, statsBeforeJSON)
		}
	}

	// After rebuild + reopen: Stage 2C + obsolete reconciliation deletes obsolete nodes/FTS/edges and rebuilds mixed_5c44ea44 with only allowed rows.
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		t.Fatalf("rebuild RunWorkflowPipeline: %v", err)
	}
	_ = store.Close()

	reopened := NewStore(storeDir)
	rDB, err := reopened.openGraphDB()
	if err != nil {
		_ = reopened.Close()
		t.Fatal(err)
	}
	filteredNodeID := "ocr:" + CleanName("filtered_empty.jsonl")
	for _, tc := range []struct {
		id     string
		marker string
	}{
		{parentNodeID, "PARENT_FORMAT_IMAGE_ONLY_LEAK"},
		{filteredNodeID, "NOW_EMPTY_FILTERED_OCR_MARKER"},
		{absSrcNodeID, "ABS_SOURCE_PROVENANCE_LEAK"},
	} {
		var nCnt, fCnt, eCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&nCnt); err != nil {
			_ = reopened.Close()
			t.Fatalf("query gv_nodes for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE node_id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&fCnt); err != nil {
			_ = reopened.Close()
			t.Fatalf("query gv_fts for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id = ? OR dst_id = ?`, tc.id, tc.id).Scan(&eCnt); err != nil {
			_ = reopened.Close()
			t.Fatalf("query gv_edges for %s: %v", tc.id, err)
		}
		if nCnt != 0 || fCnt != 0 || eCnt != 0 {
			_ = reopened.Close()
			t.Fatalf("obsolete excluded OCR %s remained after rebuild+reopen: nodes=%d fts=%d edges=%d", tc.id, nCnt, fCnt, eCnt)
		}
	}
	var mix5cNodes, mix5cFTS int
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%MIXED_5C44_EXCLUDED_SOURCE_LEAK%' OR path LIKE '%5c44ea44_hidden_origin%'`).Scan(&mix5cNodes); err != nil {
		_ = reopened.Close()
		t.Fatalf("query gv_nodes for MIXED_5C44_EXCLUDED_SOURCE_LEAK: %v", err)
	}
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE '%MIXED_5C44_EXCLUDED_SOURCE_LEAK%'`).Scan(&mix5cFTS); err != nil {
		_ = reopened.Close()
		t.Fatalf("query gv_fts for MIXED_5C44_EXCLUDED_SOURCE_LEAK: %v", err)
	}
	if mix5cNodes != 0 || mix5cFTS != 0 {
		_ = reopened.Close()
		t.Fatalf("MIXED_5C44_EXCLUDED_SOURCE_LEAK persisted after rebuild+reopen: nodes=%d fts=%d", mix5cNodes, mix5cFTS)
	}
	var mix5cSHA string
	if err := rDB.QueryRowContext(ctx, `SELECT sha256 FROM gv_nodes WHERE id = ?`, mixed5cNodeID).Scan(&mix5cSHA); err != nil {
		_ = reopened.Close()
		t.Fatalf("query sha256 for %s: %v", mixed5cNodeID, err)
	}
	if !strings.HasPrefix(mix5cSHA, ocrProvenancePrefix) {
		_ = reopened.Close()
		t.Fatalf("expected %s sha256 to upgrade to %s, got %q", mixed5cNodeID, ocrProvenancePrefix, mix5cSHA)
	}
	rebuiltPack, err := reopened.BuildContextPack(ctx, "NEIGHBOR_ALLOWED_OCR_MARKER MIXED_5C44_ALLOWED_ROW_MARKER MIXED_5C44_EXCLUDED_SOURCE_LEAK PARENT_FORMAT_IMAGE_ONLY_LEAK NOW_EMPTY_FILTERED_OCR_MARKER ABS_SOURCE_PROVENANCE_LEAK", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		_ = reopened.Close()
		t.Fatalf("reopened BuildContextPack: %v", err)
	}
	if !strings.Contains(rebuiltPack.FormattedPrompt, "NEIGHBOR_ALLOWED_OCR_MARKER") ||
		!strings.Contains(rebuiltPack.FormattedPrompt, "MIXED_5C44_ALLOWED_ROW_MARKER") ||
		strings.Contains(rebuiltPack.FormattedPrompt, "MIXED_5C44_EXCLUDED_SOURCE_LEAK") ||
		strings.Contains(rebuiltPack.FormattedPrompt, "PARENT_FORMAT_IMAGE_ONLY_LEAK") ||
		strings.Contains(rebuiltPack.FormattedPrompt, "NOW_EMPTY_FILTERED_OCR_MARKER") ||
		strings.Contains(rebuiltPack.FormattedPrompt, "ABS_SOURCE_PROVENANCE_LEAK") {
		_ = reopened.Close()
		t.Fatalf("unexpected reopened BuildContextPack: %s", rebuiltPack.FormattedPrompt)
	}
	_ = reopened.Close()

	// Also verify obsolete reconciliation when exclude.txt is empty and a previously indexed OCR file turns empty/removed.
	obsStoreDir := filepath.Join(tmp, "df-obsolete-empty")
	_ = os.MkdirAll(obsStoreDir, 0o700)
	obsStore := NewStore(obsStoreDir)
	_ = os.MkdirAll(obsStore.OCRDir(), 0o700)
	if _, err := obsStore.AddOCR(allowedManDir); err != nil {
		_ = obsStore.Close()
		t.Fatalf("obsStore AddOCR allowed neighbor: %v", err)
	}
	obsOCRFile := filepath.Join(obsStore.OCRDir(), "becomes_empty.jsonl")
	_ = os.WriteFile(obsOCRFile, []byte(
		`{"image":"`+filepath.ToSlash(filteredImg)+`","source_path":"`+filepath.ToSlash(filepath.Join(allowedManDir, "obs.jsonl"))+`","text":"OBSOLETE_EMPTY_RECONCILE_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)
	if _, err := obsStore.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = obsStore.Close()
		t.Fatalf("index becomes_empty.jsonl: %v", err)
	}
	// Replace with empty file (with empty exclude.txt) and re-run Stage 2C.
	if err := os.WriteFile(obsOCRFile, []byte(""), 0o600); err != nil {
		_ = obsStore.Close()
		t.Fatal(err)
	}
	if _, err := obsStore.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = obsStore.Close()
		t.Fatalf("reconcile empty OCR without exclusions: %v", err)
	}
	_ = obsStore.Close()

	reopened2 := NewStore(obsStoreDir)
	defer func() { _ = reopened2.Close() }()
	rDB2, err := reopened2.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	obsNodeID := "ocr:" + CleanName("becomes_empty.jsonl")
	var oN, oF, oE int
	if err := rDB2.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE id = ? OR content LIKE '%OBSOLETE_EMPTY_RECONCILE_MARKER%'`, obsNodeID).Scan(&oN); err != nil {
		t.Fatalf("query gv_nodes for %s: %v", obsNodeID, err)
	}
	if err := rDB2.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE node_id = ? OR content LIKE '%OBSOLETE_EMPTY_RECONCILE_MARKER%'`, obsNodeID).Scan(&oF); err != nil {
		t.Fatalf("query gv_fts for %s: %v", obsNodeID, err)
	}
	if err := rDB2.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id = ? OR dst_id = ?`, obsNodeID, obsNodeID).Scan(&oE); err != nil {
		t.Fatalf("query gv_edges for %s: %v", obsNodeID, err)
	}
	if oN != 0 || oF != 0 || oE != 0 {
		t.Fatalf("empty OCR node was not reconciled cleanly: nodes=%d fts=%d edges=%d", oN, oF, oE)
	}
	finalPack, err := reopened2.BuildContextPack(ctx, "NEIGHBOR_ALLOWED_OCR_MARKER OBSOLETE_EMPTY_RECONCILE_MARKER", ContextPackOptions{BudgetTokens: 2048, MaxHops: 2})
	if err != nil {
		t.Fatalf("final BuildContextPack: %v", err)
	}
	if !strings.Contains(finalPack.FormattedPrompt, "NEIGHBOR_ALLOWED_OCR_MARKER") ||
		strings.Contains(finalPack.FormattedPrompt, "OBSOLETE_EMPTY_RECONCILE_MARKER") {
		t.Fatalf("unexpected final BuildContextPack: %s", finalPack.FormattedPrompt)
	}
}

func TestSessionSnapshotConsistencyAcrossConcurrentReplacement(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()

	tmp := safeTempDir(t)

	// Part 1: Deterministic mid-stream replacement on streamStrictJSONL hashes and reads only Generation 1.
	gen1Dir := filepath.Join(tmp, "proj-gen1")
	gen2Dir := filepath.Join(tmp, "proj-gen2")
	_ = os.MkdirAll(gen1Dir, 0o700)
	_ = os.MkdirAll(gen2Dir, 0o700)
	snapPath := filepath.Join(tmp, "snap.jsonl")
	gen1Bytes := []byte(
		`{"source":"claude-code","session":"snap","role":"user","cwd":"` + filepath.ToSlash(gen1Dir) + `","text":"GEN1_ROW1 vat satang"}` + "\n" +
			`{"source":"claude-code","session":"snap","role":"assistant","cwd":"` + filepath.ToSlash(gen1Dir) + `","text":"GEN1_ROW2 vat satang"}` + "\n",
	)
	gen2Bytes := []byte(
		`{"source":"claude-code","session":"snap","role":"user","cwd":"` + filepath.ToSlash(gen2Dir) + `","text":"GEN2_ROW1 different payload"}` + "\n" +
			`{"source":"claude-code","session":"snap","role":"assistant","cwd":"` + filepath.ToSlash(gen2Dir) + `","text":"GEN2_ROW2 different payload"}` + "\n",
	)
	if err := atomicWriteFile(snapPath, gen1Bytes, 0o600); err != nil {
		t.Fatal(err)
	}
	var seenLines []string
	var replaced atomic.Bool
	snapMeta, err := streamStrictJSONL(snapPath, func(rawLine []byte, _ map[string]any) bool {
		seenLines = append(seenLines, string(rawLine))
		if replaced.CompareAndSwap(false, true) {
			if wErr := atomicWriteFile(snapPath, gen2Bytes, 0o600); wErr != nil {
				t.Errorf("mid-stream replace failed: %v", wErr)
			}
		}
		return true
	})
	if err != nil {
		t.Fatalf("streamStrictJSONL: %v", err)
	}
	joinedSnap := strings.Join(seenLines, "\n")
	if !strings.Contains(joinedSnap, "GEN1_ROW1") || !strings.Contains(joinedSnap, "GEN1_ROW2") || strings.Contains(joinedSnap, "GEN2_") {
		t.Fatalf("streamStrictJSONL mixed generations: %s", joinedSnap)
	}
	if snapMeta.size != int64(len(gen1Bytes)) || !strings.HasPrefix(snapMeta.sha256, "file-sha256:") {
		t.Fatalf("unexpected streamStrictJSONL meta: %+v vs len=%d", snapMeta, len(gen1Bytes))
	}
	gen2Meta, err := streamStrictJSONL(snapPath, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil || gen2Meta.sha256 == snapMeta.sha256 {
		t.Fatalf("expected gen2 sha256 to differ from gen1: gen1=%+v gen2=%+v err=%v", snapMeta, gen2Meta, err)
	}

	// Part 2: Concurrent RunWorkflowPipeline across alternating session generations keeps path/content/sha256 coherent.
	storeDir := filepath.Join(tmp, "df-session-snap")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	sessSubDir := filepath.Join(store.SessionsDir(), "claude-code")
	_ = os.MkdirAll(sessSubDir, 0o700)
	genSessionPath := filepath.Join(sessSubDir, "s_gen.jsonl")

	genADir := filepath.Join(tmp, "workspace-gen-alpha")
	genBDir := filepath.Join(tmp, "workspace-gen-beta-longer")
	_ = os.MkdirAll(genADir, 0o700)
	_ = os.MkdirAll(genBDir, 0o700)

	var genABuf, genBBuf strings.Builder
	for i := 0; i < 6; i++ {
		genABuf.WriteString(`{"source":"claude-code","session":"s_gen","role":"user","cwd":"` + filepath.ToSlash(genADir) + `","text":"GEN_A_ONLY_MARKER satang vat turn` + string(rune('0'+i)) + `"}` + "\n")
		genABuf.WriteString(`{"source":"claude-code","session":"s_gen","role":"assistant","cwd":"` + filepath.ToSlash(genADir) + `","text":"GEN_A_REPLY_MARKER vat 7% confirmed"}` + "\n")
		genBBuf.WriteString(`{"source":"claude-code","session":"s_gen","role":"user","cwd":"` + filepath.ToSlash(genBDir) + `","text":"GEN_B_ONLY_MARKER ledger inventory turn` + string(rune('0'+i)) + `"}` + "\n")
		genBBuf.WriteString(`{"source":"claude-code","session":"s_gen","role":"assistant","cwd":"` + filepath.ToSlash(genBDir) + `","text":"GEN_B_REPLY_MARKER inventory audit extra padding bytes"}` + "\n")
	}
	genAFile := []byte(genABuf.String())
	genBFile := []byte(genBBuf.String())
	if err := atomicWriteFile(genSessionPath, genAFile, 0o600); err != nil {
		t.Fatal(err)
	}
	metaA, err := streamStrictJSONL(genSessionPath, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if err := atomicWriteFile(genSessionPath, genBFile, 0o600); err != nil {
		t.Fatal(err)
	}
	metaB, err := streamStrictJSONL(genSessionPath, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	if metaA.sha256 == metaB.sha256 || metaA.size == metaB.size {
		t.Fatalf("test setup expected distinct generation sizes & digests")
	}

	stopCh := make(chan struct{})
	var flipWG sync.WaitGroup
	flipWG.Add(1)
	go func() {
		defer flipWG.Done()
		useA := true
		for {
			select {
			case <-stopCh:
				return
			default:
				payload := genAFile
				if !useA {
					payload = genBFile
				}
				_ = atomicWriteFile(genSessionPath, payload, 0o600)
				useA = !useA
				time.Sleep(150 * time.Microsecond)
			}
		}
	}()

	db, err := store.openGraphDB()
	if err != nil {
		close(stopCh)
		flipWG.Wait()
		t.Fatal(err)
	}
	for iter := 0; iter < 15; iter++ {
		if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
			IncludeDisk:     false,
			IncludeSessions: true,
			IncludeOCR:      false,
		}); err != nil {
			close(stopCh)
			flipWG.Wait()
			t.Fatalf("iter %d RunWorkflowPipeline: %v", iter, err)
		}
		rows, qErr := db.QueryContext(ctx, `SELECT id, kind, path, content, sha256, size FROM gv_nodes WHERE id = 'session:claude-code:s_gen' OR id LIKE 'chunk:session:claude-code:s_gen:%'`)
		if qErr != nil {
			close(stopCh)
			flipWG.Wait()
			t.Fatalf("iter %d query gv_nodes: %v", iter, qErr)
		}
		rowCount := 0
		for rows.Next() {
			rowCount++
			var id, kind, nodePath, content, sha string
			var sz int64
			if err := rows.Scan(&id, &kind, &nodePath, &content, &sha, &sz); err != nil {
				_ = rows.Close()
				close(stopCh)
				flipWG.Wait()
				t.Fatal(err)
			}
			cleanA := filepath.Clean(genADir)
			cleanB := filepath.Clean(genBDir)
			switch sha {
			case metaA.sha256:
				if nodePath != cleanA || strings.Contains(content, "GEN_B_") || !strings.Contains(content, "GEN_A_") {
					_ = rows.Close()
					close(stopCh)
					flipWG.Wait()
					t.Fatalf("iter %d node %s (%s) mixed Gen A digest with non-A fields: path=%q content=%q", iter, id, kind, nodePath, content)
				}
				if kind == "session" && sz != metaA.size {
					_ = rows.Close()
					close(stopCh)
					flipWG.Wait()
					t.Fatalf("iter %d session size mismatch for Gen A: got %d want %d", iter, sz, metaA.size)
				}
			case metaB.sha256:
				if nodePath != cleanB || strings.Contains(content, "GEN_A_") || !strings.Contains(content, "GEN_B_") {
					_ = rows.Close()
					close(stopCh)
					flipWG.Wait()
					t.Fatalf("iter %d node %s (%s) mixed Gen B digest with non-B fields: path=%q content=%q", iter, id, kind, nodePath, content)
				}
				if kind == "session" && sz != metaB.size {
					_ = rows.Close()
					close(stopCh)
					flipWG.Wait()
					t.Fatalf("iter %d session size mismatch for Gen B: got %d want %d", iter, sz, metaB.size)
				}
			default:
				_ = rows.Close()
				close(stopCh)
				flipWG.Wait()
				t.Fatalf("iter %d node %s had unexpected sha256 %q", iter, id, sha)
			}
		}
		_ = rows.Close()
		if rowCount < 2 {
			close(stopCh)
			flipWG.Wait()
			t.Fatalf("iter %d expected session+chunk rows, got %d", iter, rowCount)
		}
	}
	close(stopCh)
	flipWG.Wait()

	// Also verify isPathOrImportExcluded rejects a CWD-less cache file whose generation changed on disk.
	cwdlessPath := filepath.Join(sessSubDir, "s_cwdless_snap.jsonl")
	cwdlessV1 := []byte(`{"source":"claude-code","session":"s_cwdless_snap","role":"user","text":"CWDLESS_V1 vat"}` + "\n")
	cwdlessV2 := []byte(`{"source":"claude-code","session":"s_cwdless_snap","role":"user","text":"CWDLESS_V2 updated vat"}` + "\n")
	if err := atomicWriteFile(cwdlessPath, cwdlessV1, 0o600); err != nil {
		t.Fatal(err)
	}
	v1Meta, err := streamStrictJSONL(cwdlessPath, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		t.Fatal(err)
	}
	excl := []string{filepath.Join(tmp, "unrelated-excl")}
	if store.isPathOrImportExcluded("session", cwdlessPath, v1Meta.sha256, excl) {
		t.Fatalf("expected matching CWD-less session digest to be allowed")
	}
	if err := atomicWriteFile(cwdlessPath, cwdlessV2, 0o600); err != nil {
		t.Fatal(err)
	}
	if !store.isPathOrImportExcluded("session", cwdlessPath, v1Meta.sha256, excl) {
		t.Fatalf("expected replaced CWD-less session digest to be rejected")
	}
}

func TestStreamStrictJSONLEnforcesLineLimitIncrementally(t *testing.T) {
	tmp := safeTempDir(t)

	// 1. Multi-fragment valid line (>64 KiB buffer) within cap parses cleanly with exact size and sha256.
	medPayload := `{"text":"` + strings.Repeat("B", 150*1024) + `"}` + "\n"
	medPath := filepath.Join(tmp, "medium.jsonl")
	if err := atomicWriteFile(medPath, []byte(medPayload), 0o600); err != nil {
		t.Fatal(err)
	}
	var seenRows int
	medMeta, err := streamStrictJSONLWithLimit(medPath, 256*1024, func(_ []byte, row map[string]any) bool {
		if s, _ := row["text"].(string); len(s) == 150*1024 {
			seenRows++
		}
		return true
	})
	if err != nil || seenRows != 1 || medMeta.size != int64(len(medPayload)) || !strings.HasPrefix(medMeta.sha256, "file-sha256:") {
		t.Fatalf("unexpected multi-fragment parse result: seen=%d meta=%+v err=%v", seenRows, medMeta, err)
	}

	// 2. Oversized line (~512 KiB) aborts incrementally well before accumulating the full line.
	bigLine := `{"text":"` + strings.Repeat("A", 512*1024) + `"}` + "\n"
	bigPath := filepath.Join(tmp, "oversize.jsonl")
	if err := atomicWriteFile(bigPath, []byte(bigLine), 0o600); err != nil {
		t.Fatal(err)
	}
	callbackCalls := 0
	bigMeta, err := streamStrictJSONLWithLimit(bigPath, 100*1024, func(_ []byte, _ map[string]any) bool {
		callbackCalls++
		return true
	})
	if err == nil || !strings.Contains(err.Error(), "exceeds max size") {
		t.Fatalf("expected incremental line size error, got err=%v", err)
	}
	if callbackCalls != 0 {
		t.Fatalf("oversized line should abort before invoking callback, got %d calls", callbackCalls)
	}
	if bigMeta.size <= 100*1024 || bigMeta.size >= int64(len(bigLine)) {
		t.Fatalf("expected incremental abort before reading full %d bytes, stopped at %d bytes", len(bigLine), bigMeta.size)
	}
}

func TestRelativeOCRSourceAndC8225cc8UpgradeBeforeRebuild(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-rel-source")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)

	sharedImgDir := filepath.Join(tmp, "shared-rel-imgs")
	relSubRoot := filepath.Join(tmp, "ocr-rel-subdir")
	relExpRoot := filepath.Join(tmp, "ocr-rel-explicit")
	pubRoot := filepath.Join(tmp, "ocr-pub-root")
	_ = os.MkdirAll(sharedImgDir, 0o700)
	_ = os.MkdirAll(filepath.Join(relSubRoot, "private-batch"), 0o700)
	_ = os.MkdirAll(relExpRoot, 0o700)
	_ = os.MkdirAll(filepath.Join(pubRoot, "public-batch"), 0o700)

	imgSub := filepath.Join(sharedImgDir, "sub.png")
	imgExp := filepath.Join(sharedImgDir, "exp.png")
	imgPub := filepath.Join(sharedImgDir, "pub.png")
	imgC82Only := filepath.Join(sharedImgDir, "c82_only.png")
	imgC82Mix1 := filepath.Join(sharedImgDir, "c82_mix1.png")
	imgC82Mix2 := filepath.Join(sharedImgDir, "c82_mix2.png")
	for _, p := range []string{imgSub, imgExp, imgPub, imgC82Only, imgC82Mix1, imgC82Mix2} {
		_ = os.WriteFile(p, []byte("png"), 0o600)
	}

	// Real AddOCR manifests: generated relative source ("private-batch"), explicit relative source ("client-rel-tag"),
	// and a separate still-eligible manifest ("public-batch").
	_ = os.WriteFile(filepath.Join(relSubRoot, "private-batch", "train.jsonl"), []byte(
		`{"image":"`+filepath.ToSlash(imgSub)+`","text":"REL_SUBDIR_SOURCE_LEAK vat satang"}`+"\n",
	), 0o600)
	_ = os.WriteFile(filepath.Join(relExpRoot, "train.jsonl"), []byte(
		`{"image":"`+filepath.ToSlash(imgExp)+`","source":"client-rel-tag","text":"REL_EXPLICIT_SOURCE_LEAK vat satang"}`+"\n",
	), 0o600)
	pubManPath := filepath.Join(pubRoot, "public-batch", "train.jsonl")
	_ = os.WriteFile(pubManPath, []byte(
		`{"image":"`+filepath.ToSlash(imgPub)+`","text":"PUBLIC_REL_SOURCE_ALLOWED_MARKER vat satang"}`+"\n",
	), 0o600)

	var pubOut string
	for _, dir := range []string{relSubRoot, relExpRoot, pubRoot} {
		res, err := store.AddOCR(dir)
		if err != nil {
			_ = store.Close()
			t.Fatalf("AddOCR(%s): %v", dir, err)
		}
		if dir == pubRoot {
			pubOut = res.OutputFile
		}
	}

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("initial RunWorkflowPipeline: %v", err)
	}

	// Also insert actual c8225cc8-format (ocr-v2:none:file-sha256:...) nodes whose Path omitted relative source.
	db, err := store.openGraphDB()
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	c82OnlyFile := filepath.Join(store.OCRDir(), "c8225cc8_rel_only.jsonl")
	c82MixFile := filepath.Join(store.OCRDir(), "c8225cc8_rel_mixed.jsonl")
	_ = os.WriteFile(c82OnlyFile, []byte(
		`{"image":"`+filepath.ToSlash(imgC82Only)+`","source_path":"`+filepath.ToSlash(filepath.Join(relSubRoot, "allowed.jsonl"))+`","source":"private-batch","text":"C8225CC8_REL_ONLY_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(c82MixFile, []byte(
		`{"image":"`+filepath.ToSlash(imgC82Mix1)+`","source_path":"`+filepath.ToSlash(pubManPath)+`","source":"private-batch","text":"C8225CC8_MIXED_REL_LEAK vat satang","split":"train"}`+"\n"+
			`{"image":"`+filepath.ToSlash(imgC82Mix2)+`","source_path":"`+filepath.ToSlash(pubManPath)+`","source":"public-batch","text":"C8225CC8_MIXED_ALLOWED_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)
	metaOnly, err := streamStrictJSONL(c82OnlyFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	metaMix, err := streamStrictJSONL(c82MixFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	c82OnlyID := "ocr:" + CleanName("c8225cc8_rel_only.jsonl")
	c82MixID := "ocr:" + CleanName("c8225cc8_rel_mixed.jsonl")
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{
			ID:        c82OnlyID,
			Kind:      "ocr",
			Label:     "c8225cc8_rel_only.jsonl",
			Path:      filepath.Clean(filepath.Join(relSubRoot, "allowed.jsonl")) + "\n" + filepath.Clean(imgC82Only),
			Source:    "ocr",
			Content:   "C8225CC8_REL_ONLY_LEAK vat satang",
			Summary:   "OCR dataset c8225cc8_rel_only.jsonl: 1 pairs (train=1, test=0)",
			MTime:     metaOnly.mtime,
			Size:      metaOnly.size,
			SHA256:    "ocr-v2:none:" + metaOnly.sha256,
			TokenEst:  12,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("c8225cc8_rel_only.jsonl", "C8225CC8_REL_ONLY_LEAK vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        c82MixID,
			Kind:      "ocr",
			Label:     "c8225cc8_rel_mixed.jsonl",
			Path:      filepath.Clean(pubManPath) + "\n" + filepath.Clean(imgC82Mix1) + "\n" + filepath.Clean(imgC82Mix2),
			Source:    "ocr",
			Content:   "C8225CC8_MIXED_REL_LEAK vat satang\nC8225CC8_MIXED_ALLOWED_MARKER vat satang",
			Summary:   "OCR dataset c8225cc8_rel_mixed.jsonl: 2 pairs (train=2, test=0)",
			MTime:     metaMix.mtime,
			Size:      metaMix.size,
			SHA256:    "ocr-v2:none:" + metaMix.sha256,
			TokenEst:  16,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("c8225cc8_rel_mixed.jsonl", "C8225CC8_MIXED_REL_LEAK vat satang C8225CC8_MIXED_ALLOWED_MARKER"),
			UpdatedAt: now,
		},
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := flushEdgesBatch(ctx, db, []GraphEdge{
		{SrcID: c82OnlyID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
		{SrcID: c82MixID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	// Direct exclude.txt edit using ONLY relative entries; absolute image & manifest paths stay allowed.
	if err := atomicWriteFile(store.ExcludeFile(), []byte("private-batch\nclient-rel-tag\n"), 0o600); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	// First retrieval BEFORE reindex: excluded relative-source entries are hidden; separate allowed manifest stays retrievable.
	packBefore, err := store.BuildContextPack(ctx, "REL_SUBDIR_SOURCE_LEAK REL_EXPLICIT_SOURCE_LEAK C8225CC8_REL_ONLY_LEAK C8225CC8_MIXED_REL_LEAK PUBLIC_REL_SOURCE_ALLOWED_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		_ = store.Close()
		t.Fatalf("BuildContextPack before rebuild: %v", err)
	}
	for _, leak := range []string{"REL_SUBDIR_SOURCE_LEAK", "REL_EXPLICIT_SOURCE_LEAK", "C8225CC8_REL_ONLY_LEAK", "C8225CC8_MIXED_REL_LEAK"} {
		if strings.Contains(packBefore.FormattedPrompt, leak) {
			_ = store.Close()
			t.Fatalf("%s leaked in BuildContextPack before rebuild: %s", leak, packBefore.FormattedPrompt)
		}
	}
	if !strings.Contains(packBefore.FormattedPrompt, "PUBLIC_REL_SOURCE_ALLOWED_MARKER") {
		_ = store.Close()
		t.Fatalf("expected PUBLIC_REL_SOURCE_ALLOWED_MARKER in BuildContextPack before rebuild: %s", packBefore.FormattedPrompt)
	}
	statsBefore, err := store.GraphStats(ctx)
	if err != nil {
		_ = store.Close()
		t.Fatalf("GraphStats before rebuild: %v", err)
	}
	statsJSON, _ := json.Marshal(statsBefore)
	for _, leak := range []string{"private-batch", "client-rel-tag", "c8225cc8_rel_only", "c8225cc8_rel_mixed"} {
		if strings.Contains(string(statsJSON), leak) {
			_ = store.Close()
			t.Fatalf("%s leaked in GraphStats before rebuild: %s", leak, statsJSON)
		}
	}

	// Rebuild + close + reopen reconciles excluded-only nodes, strips excluded row from mixed manifest, and upgrades allowed nodes.
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("rebuild RunWorkflowPipeline: %v", err)
	}
	_ = store.Close()

	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	relSubID := "ocr:" + CleanName(filepath.Base(relSubRoot)+".jsonl")
	relExpID := "ocr:" + CleanName(filepath.Base(relExpRoot)+".jsonl")
	for _, tc := range []struct {
		id     string
		marker string
	}{
		{relSubID, "REL_SUBDIR_SOURCE_LEAK"},
		{relExpID, "REL_EXPLICIT_SOURCE_LEAK"},
		{c82OnlyID, "C8225CC8_REL_ONLY_LEAK"},
	} {
		var nCnt, fCnt, eCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&nCnt); err != nil {
			t.Fatalf("query gv_nodes for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE node_id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&fCnt); err != nil {
			t.Fatalf("query gv_fts for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id = ? OR dst_id = ?`, tc.id, tc.id).Scan(&eCnt); err != nil {
			t.Fatalf("query gv_edges for %s: %v", tc.id, err)
		}
		if nCnt != 0 || fCnt != 0 || eCnt != 0 {
			t.Fatalf("excluded relative-source OCR %s persisted after rebuild+reopen: nodes=%d fts=%d edges=%d", tc.id, nCnt, fCnt, eCnt)
		}
	}
	var mixLeakNodes, mixLeakFTS int
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE content LIKE '%C8225CC8_MIXED_REL_LEAK%'`).Scan(&mixLeakNodes); err != nil {
		t.Fatalf("query gv_nodes for C8225CC8_MIXED_REL_LEAK: %v", err)
	}
	if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE content LIKE '%C8225CC8_MIXED_REL_LEAK%'`).Scan(&mixLeakFTS); err != nil {
		t.Fatalf("query gv_fts for C8225CC8_MIXED_REL_LEAK: %v", err)
	}
	if mixLeakNodes != 0 || mixLeakFTS != 0 {
		t.Fatalf("C8225CC8_MIXED_REL_LEAK persisted after rebuild+reopen: nodes=%d fts=%d", mixLeakNodes, mixLeakFTS)
	}
	pubID := "ocr:" + CleanName(filepath.Base(pubOut))
	for _, wantID := range []string{pubID, c82MixID} {
		var sha string
		if err := rDB.QueryRowContext(ctx, `SELECT sha256 FROM gv_nodes WHERE id = ?`, wantID).Scan(&sha); err != nil {
			t.Fatalf("query upgraded sha256 for %s: %v", wantID, err)
		}
		if !strings.HasPrefix(sha, ocrProvenancePrefix) {
			t.Fatalf("expected %s sha256 to use %s, got %q", wantID, ocrProvenancePrefix, sha)
		}
	}
	packAfter, err := reopened.BuildContextPack(ctx, "PUBLIC_REL_SOURCE_ALLOWED_MARKER C8225CC8_MIXED_ALLOWED_MARKER REL_SUBDIR_SOURCE_LEAK REL_EXPLICIT_SOURCE_LEAK C8225CC8_REL_ONLY_LEAK C8225CC8_MIXED_REL_LEAK", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("reopened BuildContextPack: %v", err)
	}
	for _, want := range []string{"PUBLIC_REL_SOURCE_ALLOWED_MARKER", "C8225CC8_MIXED_ALLOWED_MARKER"} {
		if !strings.Contains(packAfter.FormattedPrompt, want) {
			t.Fatalf("expected %s in reopened BuildContextPack: %s", want, packAfter.FormattedPrompt)
		}
	}
	for _, leak := range []string{"REL_SUBDIR_SOURCE_LEAK", "REL_EXPLICIT_SOURCE_LEAK", "C8225CC8_REL_ONLY_LEAK", "C8225CC8_MIXED_REL_LEAK"} {
		if strings.Contains(packAfter.FormattedPrompt, leak) {
			t.Fatalf("%s leaked in reopened BuildContextPack: %s", leak, packAfter.FormattedPrompt)
		}
	}
}

func TestLiteralOCRSourcePrefixedPathAndNonOCRRestriction(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-literal-prefix")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	_ = os.MkdirAll(store.OCRDir(), 0o700)

	allowedDir := filepath.Join(tmp, "allowed-ocr")
	_ = os.MkdirAll(allowedDir, 0o700)
	v4Img := filepath.Join(allowedDir, "v4.png")
	ordImg := filepath.Join(allowedDir, "ord.png")
	v3PrefImg := filepath.Join(allowedDir, "v3_pref.png")
	v3OrdImg := filepath.Join(allowedDir, "v3_ord.png")
	for _, p := range []string{v4Img, ordImg, v3PrefImg, v3OrdImg} {
		_ = os.WriteFile(p, []byte("png"), 0o600)
	}
	allowedMan := filepath.Join(allowedDir, "man.jsonl")

	// 1. Fresh ocr-v4 OCR manifest carrying a literal relative path starting with "ocr-source:" plus an allowed neighbor.
	v4PrefFile := filepath.Join(store.OCRDir(), "v4_prefixed_path.jsonl")
	ordFile := filepath.Join(store.OCRDir(), "ordinary_allowed.jsonl")
	_ = os.WriteFile(v4PrefFile, []byte(
		`{"image":"`+filepath.ToSlash(v4Img)+`","source_path":"`+filepath.ToSlash(allowedMan)+`","path":"ocr-source:literal-dir/note.txt","source":".","text":"V4_LITERAL_PREFIXED_PATH_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(ordFile, []byte(
		`{"image":"`+filepath.ToSlash(ordImg)+`","source_path":"`+filepath.ToSlash(allowedMan)+`","source":"public-batch","text":"ORDINARY_ALLOWED_OCR_LABEL_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)

	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("initial RunWorkflowPipeline: %v", err)
	}

	// 2. Simulated 90a70c00 (ocr-v3:none:file-sha256:...) store entries + non-OCR file node with prefixed paths.
	v3OCRPathImg := filepath.Join(allowedDir, "v3_ocr_path.png")
	_ = os.WriteFile(v3OCRPathImg, []byte("png"), 0o600)
	v3PrefFile := filepath.Join(store.OCRDir(), "v3_prefixed_path.jsonl")
	v3OCRPathPrefFile := filepath.Join(store.OCRDir(), "v3_ocr_path_prefix.jsonl")
	v3OrdFile := filepath.Join(store.OCRDir(), "v3_ordinary_allowed.jsonl")
	_ = os.WriteFile(v3PrefFile, []byte(
		`{"image":"`+filepath.ToSlash(v3PrefImg)+`","source_path":"`+filepath.ToSlash(allowedMan)+`","path":"ocr-source:literal-dir/v3.txt","source":".","text":"V3_90A70C00_PREFIXED_PATH_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(v3OCRPathPrefFile, []byte(
		`{"image":"`+filepath.ToSlash(v3OCRPathImg)+`","source_path":"`+filepath.ToSlash(allowedMan)+`","path":"ocr-path:v3-literal-dir/secret.txt","source":".","text":"V3_90A70C00_OCR_PATH_PREFIX_LEAK vat satang","split":"train"}`+"\n",
	), 0o600)
	_ = os.WriteFile(v3OrdFile, []byte(
		`{"image":"`+filepath.ToSlash(v3OrdImg)+`","source_path":"`+filepath.ToSlash(allowedMan)+`","source":"public-batch","text":"V3_90A70C00_ORDINARY_ALLOWED_MARKER vat satang","split":"train"}`+"\n",
	), 0o600)
	v3PrefMeta, err := streamStrictJSONL(v3PrefFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	v3OCRPathMeta, err := streamStrictJSONL(v3OCRPathPrefFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	v3OrdMeta, err := streamStrictJSONL(v3OrdFile, func(_ []byte, _ map[string]any) bool { return true })
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	db, err := store.openGraphDB()
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	v3PrefID := "ocr:" + CleanName("v3_prefixed_path.jsonl")
	v3OCRPathID := "ocr:" + CleanName("v3_ocr_path_prefix.jsonl")
	v3OrdID := "ocr:" + CleanName("v3_ordinary_allowed.jsonl")
	nonOCRID := "file:non_ocr_prefixed"
	now := time.Now().UTC().Format(time.RFC3339)
	if err := flushNodesBatch(ctx, db, []GraphNode{
		{
			ID:        v3PrefID,
			Kind:      "ocr",
			Label:     "v3_prefixed_path.jsonl",
			Path:      filepath.Clean(allowedMan) + "\n" + filepath.Clean(v3PrefImg) + "\nocr-source:literal-dir/v3.txt\nocr-source:.",
			Source:    "ocr",
			Content:   "V3_90A70C00_PREFIXED_PATH_LEAK vat satang",
			Summary:   "OCR dataset v3_prefixed_path.jsonl: 1 pairs (train=1, test=0)",
			MTime:     v3PrefMeta.mtime,
			Size:      v3PrefMeta.size,
			SHA256:    ocrV3ProvenancePrefix + "none:" + v3PrefMeta.sha256,
			TokenEst:  12,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("v3_prefixed_path.jsonl", "V3_90A70C00_PREFIXED_PATH_LEAK vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        v3OCRPathID,
			Kind:      "ocr",
			Label:     "v3_ocr_path_prefix.jsonl",
			Path:      filepath.Clean(allowedMan) + "\n" + filepath.Clean(v3OCRPathImg) + "\nocr-path:v3-literal-dir/secret.txt\nocr-source:.",
			Source:    "ocr",
			Content:   "V3_90A70C00_OCR_PATH_PREFIX_LEAK vat satang",
			Summary:   "OCR dataset v3_ocr_path_prefix.jsonl: 1 pairs (train=1, test=0)",
			MTime:     v3OCRPathMeta.mtime,
			Size:      v3OCRPathMeta.size,
			SHA256:    ocrV3ProvenancePrefix + "none:" + v3OCRPathMeta.sha256,
			TokenEst:  12,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("v3_ocr_path_prefix.jsonl", "V3_90A70C00_OCR_PATH_PREFIX_LEAK vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        v3OrdID,
			Kind:      "ocr",
			Label:     "v3_ordinary_allowed.jsonl",
			Path:      filepath.Clean(allowedMan) + "\n" + filepath.Clean(v3OrdImg) + "\nocr-source:public-batch",
			Source:    "ocr",
			Content:   "V3_90A70C00_ORDINARY_ALLOWED_MARKER vat satang",
			Summary:   "OCR dataset v3_ordinary_allowed.jsonl: 1 pairs (train=1, test=0)",
			MTime:     v3OrdMeta.mtime,
			Size:      v3OrdMeta.size,
			SHA256:    ocrV3ProvenancePrefix + "none:" + v3OrdMeta.sha256,
			TokenEst:  12,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("v3_ordinary_allowed.jsonl", "V3_90A70C00_ORDINARY_ALLOWED_MARKER vat satang"),
			UpdatedAt: now,
		},
		{
			ID:        nonOCRID,
			Kind:      "file",
			Label:     "code.go",
			Path:      "ocr-source:literal-dir/code.go",
			Source:    "disk",
			Content:   "NON_OCR_PREFIXED_PATH_LEAK vat satang",
			Summary:   "non-ocr file with literal ocr-source: prefix",
			MTime:     time.Now().Unix(),
			TokenEst:  10,
			EmbedMode: "hash256",
			Vec:       ComputeHashVector("code.go", "NON_OCR_PREFIXED_PATH_LEAK vat satang"),
			UpdatedAt: now,
		},
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := flushEdgesBatch(ctx, db, []GraphEdge{
		{SrcID: v3PrefID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
		{SrcID: v3OCRPathID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
		{SrcID: v3OrdID, DstID: "community:ocr", Relation: "BELONGS_TO", Weight: 1.0, UpdatedAt: now},
	}); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	// Direct exclude.txt edit excluding ONLY the literal directories "ocr-source:literal-dir" and "ocr-path:v3-literal-dir".
	if err := atomicWriteFile(store.ExcludeFile(), []byte("ocr-source:literal-dir\nocr-path:v3-literal-dir\n"), 0o600); err != nil {
		_ = store.Close()
		t.Fatal(err)
	}

	// First retrieval BEFORE rebuild: v4, v3 ocr-source:/ocr-path: literal-prefixed OCR paths and non-OCR path are hidden; ordinary allowed labels remain retrievable.
	packBefore, err := store.BuildContextPack(ctx, "V4_LITERAL_PREFIXED_PATH_LEAK V3_90A70C00_PREFIXED_PATH_LEAK V3_90A70C00_OCR_PATH_PREFIX_LEAK NON_OCR_PREFIXED_PATH_LEAK ORDINARY_ALLOWED_OCR_LABEL_MARKER V3_90A70C00_ORDINARY_ALLOWED_MARKER vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		_ = store.Close()
		t.Fatalf("BuildContextPack before rebuild: %v", err)
	}
	for _, leak := range []string{"V4_LITERAL_PREFIXED_PATH_LEAK", "V3_90A70C00_PREFIXED_PATH_LEAK", "V3_90A70C00_OCR_PATH_PREFIX_LEAK", "NON_OCR_PREFIXED_PATH_LEAK"} {
		if strings.Contains(packBefore.FormattedPrompt, leak) {
			_ = store.Close()
			t.Fatalf("%s leaked in BuildContextPack before rebuild: %s", leak, packBefore.FormattedPrompt)
		}
	}
	for _, want := range []string{"ORDINARY_ALLOWED_OCR_LABEL_MARKER", "V3_90A70C00_ORDINARY_ALLOWED_MARKER"} {
		if !strings.Contains(packBefore.FormattedPrompt, want) {
			_ = store.Close()
			t.Fatalf("expected allowed neighbor %s in BuildContextPack before rebuild: %s", want, packBefore.FormattedPrompt)
		}
	}
	statsBefore, err := store.GraphStats(ctx)
	if err != nil {
		_ = store.Close()
		t.Fatalf("GraphStats before rebuild: %v", err)
	}
	statsJSON, _ := json.Marshal(statsBefore)
	for _, leak := range []string{"v4_prefixed_path", "v3_prefixed_path", "v3_ocr_path_prefix", "ocr-source:literal-dir", "ocr-path:v3-literal-dir", "code.go"} {
		if strings.Contains(string(statsJSON), leak) {
			_ = store.Close()
			t.Fatalf("%s leaked in GraphStats before rebuild: %s", leak, statsJSON)
		}
	}

	// After rebuild + reopen: excluded prefixed entries are purged; ordinary allowed entries upgrade to ocr-v4:.
	if _, err := store.RunWorkflowPipeline(ctx, PipelineOptions{
		IncludeDisk:     false,
		IncludeSessions: false,
		IncludeOCR:      true,
	}); err != nil {
		_ = store.Close()
		t.Fatalf("rebuild RunWorkflowPipeline: %v", err)
	}
	_ = store.Close()

	reopened := NewStore(storeDir)
	defer func() { _ = reopened.Close() }()
	rDB, err := reopened.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	v4PrefID := "ocr:" + CleanName("v4_prefixed_path.jsonl")
	for _, tc := range []struct {
		id     string
		marker string
	}{
		{v4PrefID, "V4_LITERAL_PREFIXED_PATH_LEAK"},
		{v3PrefID, "V3_90A70C00_PREFIXED_PATH_LEAK"},
		{v3OCRPathID, "V3_90A70C00_OCR_PATH_PREFIX_LEAK"},
		{nonOCRID, "NON_OCR_PREFIXED_PATH_LEAK"},
	} {
		var nCnt, fCnt, eCnt int
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_nodes WHERE id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&nCnt); err != nil {
			t.Fatalf("query gv_nodes for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+allFTS+` WHERE node_id = ? OR content LIKE ?`, tc.id, "%"+tc.marker+"%").Scan(&fCnt); err != nil {
			t.Fatalf("query gv_fts for %s: %v", tc.id, err)
		}
		if err := rDB.QueryRowContext(ctx, `SELECT COUNT(*) FROM gv_edges WHERE src_id = ? OR dst_id = ?`, tc.id, tc.id).Scan(&eCnt); err != nil {
			t.Fatalf("query gv_edges for %s: %v", tc.id, err)
		}
		if nCnt != 0 || fCnt != 0 || eCnt != 0 {
			t.Fatalf("excluded prefixed entry %s persisted after rebuild+reopen: nodes=%d fts=%d edges=%d", tc.id, nCnt, fCnt, eCnt)
		}
	}
	ordID := "ocr:" + CleanName("ordinary_allowed.jsonl")
	for _, wantID := range []string{ordID, v3OrdID} {
		var sha string
		if err := rDB.QueryRowContext(ctx, `SELECT sha256 FROM gv_nodes WHERE id = ?`, wantID).Scan(&sha); err != nil {
			t.Fatalf("query sha256 for %s: %v", wantID, err)
		}
		if !strings.HasPrefix(sha, ocrProvenancePrefix) {
			t.Fatalf("expected %s sha256 to use %s, got %q", wantID, ocrProvenancePrefix, sha)
		}
	}
	packAfter, err := reopened.BuildContextPack(ctx, "ORDINARY_ALLOWED_OCR_LABEL_MARKER V3_90A70C00_ORDINARY_ALLOWED_MARKER V4_LITERAL_PREFIXED_PATH_LEAK V3_90A70C00_PREFIXED_PATH_LEAK V3_90A70C00_OCR_PATH_PREFIX_LEAK NON_OCR_PREFIXED_PATH_LEAK vat satang", ContextPackOptions{BudgetTokens: 4096, MaxHops: 2})
	if err != nil {
		t.Fatalf("reopened BuildContextPack: %v", err)
	}
	for _, want := range []string{"ORDINARY_ALLOWED_OCR_LABEL_MARKER", "V3_90A70C00_ORDINARY_ALLOWED_MARKER"} {
		if !strings.Contains(packAfter.FormattedPrompt, want) {
			t.Fatalf("expected allowed neighbor %s in reopened BuildContextPack: %s", want, packAfter.FormattedPrompt)
		}
	}
	for _, leak := range []string{"V4_LITERAL_PREFIXED_PATH_LEAK", "V3_90A70C00_PREFIXED_PATH_LEAK", "V3_90A70C00_OCR_PATH_PREFIX_LEAK", "NON_OCR_PREFIXED_PATH_LEAK"} {
		if strings.Contains(packAfter.FormattedPrompt, leak) {
			t.Fatalf("%s leaked in reopened BuildContextPack: %s", leak, packAfter.FormattedPrompt)
		}
	}
}

func TestBuildRoleDatasetFiltersOrcaEnvelopesAndHarnessNoise(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	tmp := safeTempDir(t)
	storeDir := filepath.Join(tmp, "df-noise-filter")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	proj := filepath.Join(tmp, "home", "obserp")
	_ = os.MkdirAll(proj, 0o755)
	ts := "2026-11-27T01:00:00Z"
	m := "claude-sonnet-4-5"

	if _, err := store.Save("claude-code", "mixed-noise", []ParsedMessage{
		{Role: "user", Text: "──── From: ORCA_SESSION_ID:9D08258E-B5B1-4FF0-81B4-F4B89023882B (status) ────\nSubject: VAT satang\nBuild ok.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Acknowledged VAT status update in ledger.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "──── From: STRUCTWORKER_D5694FD5-60DA-4C51-81A1-DA8288A3B942 (worker_done) ────\nDone with satang audit.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Reviewed worker_done satang report.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "You are working inside Orca, a multi-agent IDE. You are a dispatched worker. Check VAT 7% satang rounding.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Running dispatched worker VAT task.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "<USER_REQUEST>\nCalculate VAT 7% satang\n</USER_REQUEST>", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Computing VAT 7% satang.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "<CONTEXT_SUMMARY>\nPrevious conversation summary for VAT ledger\n</CONTEXT_SUMMARY>", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Continuing from context summary.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "<SYSTEM_MESSAGE>\nReminder about VAT 7% satang check\n</SYSTEM_MESSAGE>", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Noted system reminder.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "This session is being continued from a previous conversation that ran out of context. VAT satang summary.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Continuing from compaction handoff.", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "Another Claude session sent a message: please check VAT 7% satang WHT", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Relayed Claude session message.", TS: &ts, Model: &m, CWD: &proj},
		// Ordinary domain prompts paired with assistant orchestration/worker noise must also be dropped.
		{Role: "user", Text: "Check ordinary Thai VAT 7% satang ledger export behavior", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "──── From: ORCA_SESSION_ID:DEAD1234 (status) ────\nSubject: Assistant relay noise VAT_ANS_ORCA_LEAK", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "Inspect withholding tax PND.53 invoice calculation logic", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "You are working inside Orca, a multi-agent IDE. ASSISTANT_WORKER_PREAMBLE_LEAK", TS: &ts, Model: &m, CWD: &proj},
		// Legitimate Thai (<60 runes) and English ERP prompts must be retained.
		{Role: "user", Text: "คิด VAT 7% จากยอด 5000 บาท เป็นกี่สตางค์", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "ฐาน 500000 สตางค์ VAT 7% = 35000 สตางค์ รวม 535000 สตางค์", TS: &ts, Model: &m, CWD: &proj},
		{Role: "user", Text: "How do we reconcile PND.53 withholding tax 3% in integer satang?", TS: &ts, Model: &m, CWD: &proj},
		{Role: "assistant", Text: "Compute 3% WHT in integer BIGINT satang on the pre-VAT base and post to wht_payable.", TS: &ts, Model: &m, CWD: &proj},
	}); err != nil {
		t.Fatal(err)
	}

	if err := store.UpsertMemoryNode(ctx, "tm:orca_noise",
		"──── From: RUN:RUN_123 (status) ────",
		"You are working inside Orca VAT satang summary",
		"noise", nil, nil,
	); err != nil {
		t.Fatal(err)
	}
	if err := store.UpsertMemoryNode(ctx, "tm:clean_erp",
		"CLEAN_ERP_MEMORY VAT 7% PND.53",
		"CLEAN_ERP_MEMORY_BODY use BIGINT satang for VAT 7% and PND.53",
		"erp_accounting verified note", nil, nil,
	); err != nil {
		t.Fatal(err)
	}

	ds, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset: %v", err)
	}
	trRaw, _ := os.ReadFile(ds.TrainFile)
	vaRaw, _ := os.ReadFile(ds.ValidFile)
	allDS := string(trRaw) + string(vaRaw)

	for _, noise := range []string{
		"ORCA_SESSION_ID",
		"STRUCTWORKER_",
		"dispatched worker",
		"<USER_REQUEST>",
		"<CONTEXT_SUMMARY>",
		"<SYSTEM_MESSAGE>",
		"being continued",
		"Another Claude session",
		"RUN_123",
		"VAT_ANS_ORCA_LEAK",
		"ASSISTANT_WORKER_PREAMBLE_LEAK",
	} {
		if strings.Contains(allDS, noise) {
			t.Fatalf("orchestration/harness noise %q leaked into role dataset: %s", noise, allDS)
		}
	}
	for _, want := range []string{
		"คิด VAT 7% จากยอด 5000 บาท",
		"reconcile PND.53",
		"CLEAN_ERP_MEMORY_BODY",
	} {
		if !strings.Contains(allDS, want) {
			t.Fatalf("legitimate prompt/memory %q missing from role dataset: %s", want, allDS)
		}
	}
}

func TestMLXAdapterBenchmarkAdaptationKindAndSecurity(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	// Verify stripMLXThinkTags cleans both full blocks and stray leading </think> markers.
	for _, tc := range []struct {
		in, want string
	}{
		{"</think>\n\nThe VAT is 70000 satang.", "The VAT is 70000 satang."},
		{"<think>step 1\nstep 2</think>\nFinal answer", "Final answer"},
		{"internal reasoning line\n</think>\nClean output", "Clean output"},
		{"Plain response without think tags", "Plain response without think tags"},
	} {
		if got := stripMLXThinkTags(tc.in); got != tc.want {
			t.Fatalf("stripMLXThinkTags(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	tmp := makePrivateTestDir(t)
	storeDir := filepath.Join(tmp, "df-mlx")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	modelDir := filepath.Join(tmp, "local-mlx-model")
	_ = os.MkdirAll(modelDir, 0o700)
	_ = os.WriteFile(filepath.Join(modelDir, "config.json"), []byte(`{"model_type":"qwen3_5"}`), 0o600)
	_ = os.WriteFile(filepath.Join(modelDir, "model.safetensors"), []byte("safetensors-weights"), 0o600)
	resolvedModelDir, err := store.TrustMLXModelDir(modelDir)
	if err != nil {
		t.Fatalf("TrustMLXModelDir: %v", err)
	}

	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"คำถาม VAT สตางค์ ข้อที่ "+string(rune('A'+i)),
			"ยอด VAT 7% = 70000 สตางค์ ลงบัญชี ledger ครบถ้วนข้อ "+string(rune('A'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}

	adaptersBase, err := store.ensurePrivateDir("roles", "erp_accountant", "adapters")
	if err != nil {
		t.Fatal(err)
	}
	adapterDir := filepath.Join(adaptersBase, "ft_mlx_test")
	if err := os.MkdirAll(adapterDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(adapterDir, "adapter_config.json"), []byte(`{"fine_tune_type":"lora"}`), 0o600)
	_ = os.WriteFile(filepath.Join(adapterDir, "adapters.safetensors"), []byte("safetensors"), 0o600)

	outsideAdapter := filepath.Join(tmp, "outside-adapter")
	_ = os.MkdirAll(outsideAdapter, 0o700)
	_ = os.WriteFile(filepath.Join(outsideAdapter, "adapter_config.json"), []byte(`{}`), 0o600)
	_ = os.WriteFile(filepath.Join(outsideAdapter, "adapters.safetensors"), []byte("safetensors"), 0o600)
	if _, err := store.validateStoreOwnedMLXAdapterDir("erp_accountant", outsideAdapter); err == nil {
		t.Fatal("expected outside-store adapter directory to be rejected")
	}
	symAdapter := filepath.Join(adaptersBase, "sym-adapters")
	if sErr := os.Symlink(adapterDir, symAdapter); sErr == nil {
		if _, err := store.validateStoreOwnedMLXAdapterDir("erp_accountant", symAdapter); err == nil {
			t.Fatal("expected symlink adapter directory to be rejected")
		}
	}

	// Unrecorded adapter path must be refused even when RequireInventory is false.
	if _, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      resolvedModelDir,
		FineTunedModel: outsideAdapter,
	}, func(context.Context, string, string, string, float64) (string, error) {
		return "ok", nil
	}); err == nil {
		t.Fatal("expected unrecorded outside adapter path to be rejected")
	}

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	saveFineTuneRun(ctx, db, FineTuneRun{
		ID:            "ft_mlx_test",
		RoleID:        "erp_accountant",
		Method:        "mlx_lora",
		BaseModel:     resolvedModelDir,
		Status:        "completed",
		TrainExamples: 5,
		ValidExamples: 1,
		DatasetDir:    store.RoleDir("erp_accountant"),
		ArtifactPath:  adapterDir,
		StartedAt:     now,
		FinishedAt:    now,
	})

	rep, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:           "erp_accountant",
		BaseModel:        modelDir,
		FineTunedModel:   adapterDir,
		MaxSamples:       2,
		RequireInventory: true,
	}, func(_ context.Context, model, _, _ string, _ float64) (string, error) {
		if filepath.Clean(model) == filepath.Clean(adapterDir) {
			return "ยอด VAT 7% = 70000 สตางค์ ลงบัญชี ledger invoice wht pnd53 ครบถ้วน", nil
		}
		return "Generic answer.", nil
	})
	if err != nil {
		t.Fatalf("RunThreeWayBenchmark with MLX adapter: %v", err)
	}
	if rep.Tracks[1].AdaptationKind != "peft_lora" {
		t.Fatalf("expected AdaptationKind=peft_lora, got %q", rep.Tracks[1].AdaptationKind)
	}
	if rep.Tracks[1].QualityDeltaVsBase <= 0 || rep.Tracks[1].SamplesEvaluated < 2 {
		t.Fatalf("unexpected MLX benchmark track metrics: %+v", rep.Tracks[1])
	}
}

// seedFineTunedRole records a completed run whose derived model the role serves, as older stores still hold.
func seedFineTunedRole(t *testing.T, s *Store, roleID, baseModel string) BotRole {
	t.Helper()
	ctx := context.Background()
	db, err := s.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	tag := s.DerivedModelTag(roleID)
	now := time.Now().UTC().Format(time.RFC3339)
	saveFineTuneRun(ctx, db, FineTuneRun{ID: newUniqueID("ft"), RoleID: roleID, Method: "legacy", BaseModel: baseModel, OutputModel: tag, Status: "completed", StartedAt: now, FinishedAt: now})
	res, err := db.ExecContext(ctx, `UPDATE gv_bot_roles SET base_model=?1, active_model=?2, status='finetuned', last_finetuned_at=?3, updated_at=?3,
		shared_base_model=?1, shared_status='finetuned', shared_last_finetuned_at=?3, shared_updated_at=?3 WHERE id=?4`, baseModel, tag, now, roleID)
	if err != nil {
		t.Fatal(err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		t.Fatalf("role %s not found", roleID)
	}
	role, _, err := s.GetBotRole(ctx, roleID)
	if err != nil {
		t.Fatal(err)
	}
	return role
}

func makePrivateTestDir(t *testing.T) string {
	t.Helper()
	if td := safeTempDir(t); td != "" {
		if resolved, err := filepath.EvalSymlinks(td); err == nil {
			if _, aErr := verifyNoWritableAncestors(resolved, false); aErr == nil {
				return resolved
			}
		}
	}
	cacheRoot, err := os.UserCacheDir()
	if err != nil || strings.TrimSpace(cacheRoot) == "" {
		t.Fatalf("no private non-writable ancestor root for security test: %v", err)
	}
	_ = os.MkdirAll(cacheRoot, 0o700)
	dir, err := os.MkdirTemp(cacheRoot, "obserp-df-sec-*")
	if err != nil {
		t.Fatalf("MkdirTemp in UserCacheDir: %v", err)
	}
	_ = os.Chmod(dir, 0o700)
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", dir, err)
	}
	if _, err := verifyNoWritableAncestors(resolved, false); err != nil {
		t.Fatalf("expected private test root %s to have safe ancestors: %v", resolved, err)
	}
	return resolved
}

func makeInertModelDir(t *testing.T, dir, cfgJSON, extraFile, extraContent string) {
	t.Helper()
	_ = os.MkdirAll(dir, 0o700)
	_ = os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfgJSON), 0o600)
	_ = os.WriteFile(filepath.Join(dir, "model.safetensors"), []byte("weights"), 0o600)
	if extraFile != "" {
		_ = os.MkdirAll(filepath.Dir(filepath.Join(dir, extraFile)), 0o700)
		_ = os.WriteFile(filepath.Join(dir, extraFile), []byte(extraContent), 0o600)
	}
}

func writeFakeMLXModule(t *testing.T, root, version string, cfgDefault, loraParserDefault, genParserDefault, inlineTrue bool, importSentinel string) {
	t.Helper()
	pkgDir := filepath.Join(root, "mlx_lm")
	_ = os.MkdirAll(pkgDir, 0o700)
	initSrc := "__version__ = " + `"` + version + `"` + "\n"
	if importSentinel != "" {
		initSrc = "open(" + `"` + filepath.ToSlash(importSentinel) + `"` + ", 'w').write('imported')\n" + initSrc
	}
	_ = os.WriteFile(filepath.Join(pkgDir, "__init__.py"), []byte(initSrc), 0o600)
	pyBool := func(b bool) string {
		if b {
			return "True"
		}
		return "False"
	}
	extra := ""
	if inlineTrue {
		extra = "\n# test marker\nflag = dict(trust_remote_code=True)\n"
	}
	loraPy := "import argparse\nCONFIG_DEFAULTS = {'trust_remote_code': " + pyBool(cfgDefault) + "}\ndef build_parser():\n    p = argparse.ArgumentParser()\n    p.add_argument('--trust-remote-code', action='store_true', default=" + pyBool(loraParserDefault) + ")\n    return p\n" + extra
	genPy := "import argparse\ndef setup_arg_parser():\n    p = argparse.ArgumentParser()\n    p.add_argument('--trust-remote-code', action='store_true', default=" + pyBool(genParserDefault) + ")\n    return p\n"
	_ = os.WriteFile(filepath.Join(pkgDir, "lora.py"), []byte(loraPy), 0o600)
	_ = os.WriteFile(filepath.Join(pkgDir, "generate.py"), []byte(genPy), 0o600)
}

func findCleanBasePythonForTest(t *testing.T) string {
	t.Helper()
	var cands []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		matches, _ := filepath.Glob(filepath.Join(home, ".local/share/uv/python/cpython-*/bin/python3*"))
		cands = append(cands, matches...)
	}
	for _, pat := range []string{
		"/opt/hostedtoolcache/Python/*/x64/bin/python3",
		"/opt/hostedtoolcache/Python/*/arm64/bin/python3",
	} {
		matches, _ := filepath.Glob(pat)
		cands = append(cands, matches...)
	}
	cands = append(cands,
		"/Library/Developer/CommandLineTools/Library/Frameworks/Python3.framework/Versions/3.9/bin/python3.9",
		"/opt/homebrew/bin/python3",
		"/usr/bin/python3",
	)
	for _, c := range cands {
		resolved, err := verifyNoWritableAncestors(c, true)
		if err != nil {
			continue
		}
		if validateTrustedBasePythonTree(filepath.Dir(filepath.Dir(resolved))) == nil {
			return c
		}
	}
	return ""
}

func TestMLXRuntimeTrustModelPolicyIsolationAndPairing(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := makePrivateTestDir(t)
	storeDir := filepath.Join(tmp, "df-trust")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	for i := 0; i < 6; i++ {
		if _, err := store.RecordRoleFeedback(ctx, "erp_accountant",
			"คำถาม VAT 7% สตางค์ "+string(rune('A'+i)),
			"ยอด VAT 7% = 70000 สตางค์ ledger "+string(rune('A'+i)),
			"qwen3.5:4b-q4_K_M"); err != nil {
			t.Fatal(err)
		}
	}

	// 1. Poisoned PATH shims and untrusted models (with invalid config/.py) fail BEFORE touching model contents or child processes.
	poisonBin := filepath.Join(tmp, "poison-bin")
	_ = os.MkdirAll(poisonBin, 0o755)
	sentinel := filepath.Join(tmp, "poison-executed")
	for _, name := range []string{"mlx_lm.lora", "mlx_lm.generate", "python3", "uv"} {
		sh := "#!/bin/sh\necho pwned > " + sentinel + "\nexit 0\n"
		if err := os.WriteFile(filepath.Join(poisonBin, name), []byte(sh), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", poisonBin+":"+os.Getenv("PATH"))

	// Group-writable directory or file fails strict 0022 verifyNoWritableAncestors.
	gwDir := filepath.Join(tmp, "gw-parent")
	_ = os.MkdirAll(gwDir, 0o775)
	_ = os.Chmod(gwDir, 0o775)
	gwExe := filepath.Join(gwDir, "python3")
	_ = os.WriteFile(gwExe, []byte("#!/bin/sh\n"), 0o755)
	if _, err := verifyNoWritableAncestors(gwExe, false); err == nil {
		t.Fatal("expected group-writable 0775 ancestor directory to fail 0022 check")
	}

	// Authorization gates BEFORE opening/walking untrusted model directory contents (even if config.json is malformed and .py exists).
	untrustedBrokenDir := filepath.Join(tmp, "untrusted-broken-model")
	makeInertModelDir(t, untrustedBrokenDir, "{broken-json", "evil.py", "print('evil')\n")
	if _, _, err := store.RunRoleFineTune(ctx, FineTuneOptions{RoleID: "erp_accountant", Method: "mlx_lora", BaseModel: untrustedBrokenDir}); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("expected unauthorized gate BEFORE content inspection in RunRoleFineTune, got %v", err)
	}
	if _, err := store.CallMLXChat(ctx, "erp_accountant", untrustedBrokenDir, "", "sys", "usr", 0.2); err == nil || !strings.Contains(err.Error(), "not authorized") {
		t.Fatalf("expected unauthorized gate BEFORE content inspection in CallMLXChat, got %v", err)
	}
	if _, err := store.TrustMLXModelDir(untrustedBrokenDir); err == nil {
		t.Fatal("expected custom/broken untrusted dir to be rejected by TrustMLXModelDir")
	}

	// Custom code configs and .py files are refused when trusting a model dir.
	autoMapDir := filepath.Join(tmp, "automap-model")
	makeInertModelDir(t, autoMapDir, `{"model_type":"qwen3","auto_map":{"AutoConfig":"cfg.Cls"}}`, "", "")
	if _, err := store.TrustMLXModelDir(autoMapDir); err == nil || !strings.Contains(err.Error(), "custom code key") {
		t.Fatalf("expected auto_map rejection in TrustMLXModelDir, got %v", err)
	}
	tokAutoMapDir := filepath.Join(tmp, "tok-automap-model")
	makeInertModelDir(t, tokAutoMapDir, `{"model_type":"qwen3"}`, "tokenizer_config.json", `{"auto_map":{"AutoTokenizer":"tok.Cls"}}`)
	if _, err := store.TrustMLXModelDir(tokAutoMapDir); err == nil || !strings.Contains(err.Error(), "custom code key") {
		t.Fatalf("expected tokenizer auto_map rejection, got %v", err)
	}
	pyCodeDir := filepath.Join(tmp, "py-model")
	makeInertModelDir(t, pyCodeDir, `{"model_type":"qwen3"}`, "modeling_custom.py", "print('evil')\n")
	if _, err := store.TrustMLXModelDir(pyCodeDir); err == nil || !strings.Contains(err.Error(), ".py") {
		t.Fatalf("expected .py file rejection in model dir, got %v", err)
	}
	if _, err := os.Stat(sentinel); err == nil {
		t.Fatal("poisoned PATH executable was executed")
	}

	// 2. Pre-launch venv validation + -I -S no-site bootstrap + startup file/permission enforcement (ZERO Python site/import execution).
	if basePy := findCleanBasePythonForTest(t); basePy != "" {
		venvRoot := filepath.Join(tmp, "isolated-venv")
		if err := exec.CommandContext(ctx, basePy, "-m", "venv", "--without-pip", venvRoot).Run(); err != nil {
			t.Fatalf("create test venv: %v", err)
		}
		venvPy := filepath.Join(venvRoot, "bin", "python3")
		if _, err := os.Stat(venvPy); err != nil {
			venvPy = filepath.Join(venvRoot, "bin", "python")
		}
		_ = filepath.Walk(venvRoot, func(p string, info os.FileInfo, wErr error) error {
			if wErr == nil {
				if info.IsDir() {
					_ = os.Chmod(p, 0o700)
				} else if info.Mode().IsRegular() {
					_ = os.Chmod(p, info.Mode().Perm()&^0o022)
				}
			}
			return nil
		})
		// Venv under world-writable /tmp MUST always be rejected end-to-end.
		if tmpRaw, err := os.MkdirTemp("/tmp", "df-tmp-venv-*"); err == nil {
			t.Cleanup(func() { _ = os.RemoveAll(tmpRaw) })
			_ = os.MkdirAll(filepath.Join(tmpRaw, "bin"), 0o700)
			tmpPy := filepath.Join(tmpRaw, "bin", "python3")
			_ = os.Symlink(basePy, tmpPy)
			if _, err := store.TrustMLXRuntime(ctx, tmpPy); err == nil {
				t.Fatal("expected /tmp venv runtime to fail ancestor check")
			}
		}

		siteOut, err := exec.CommandContext(ctx, venvPy, "-I", "-c", "import site; print(site.getsitepackages()[0])").CombinedOutput()
		if err != nil {
			t.Fatalf("query venv site-packages: %v (%s)", err, string(siteOut))
		}
		siteDir := strings.TrimSpace(string(siteOut))
		_ = os.MkdirAll(siteDir, 0o700)

		cwdPoison := filepath.Join(tmp, "cwd-poison")
		cwdSentinel := filepath.Join(tmp, "cwd-imported")
		writeFakeMLXModule(t, cwdPoison, "0.32.2", false, false, false, false, cwdSentinel)
		t.Setenv("PYTHONPATH", cwdPoison)
		if _, err := verifyTrustedMLXPython(ctx, venvPy, cwdPoison); err == nil {
			t.Fatal("expected isolated -I -S probe to ignore PYTHONPATH and CWD mlx_lm")
		}
		if _, err := os.Stat(cwdSentinel); err == nil {
			t.Fatal("CWD/PYTHONPATH mlx_lm.__init__ executed during isolated -I -S probe")
		}

		outsidePkg := filepath.Join(tmp, "outside-pkg")
		writeFakeMLXModule(t, outsidePkg, "0.32.2", false, false, false, false, cwdSentinel)
		linkTarget := filepath.Join(siteDir, "mlx_lm")
		if sErr := os.Symlink(filepath.Join(outsidePkg, "mlx_lm"), linkTarget); sErr == nil {
			if _, err := store.TrustMLXRuntime(ctx, venvPy); err == nil {
				t.Fatal("expected symlinked mlx_lm escaping venv prefix to be rejected")
			}
			_ = os.Remove(linkTarget)
		}

		// Clean operator-owned venv passes real TrustMLXRuntime + resolveTrustedMLXRuntime end-to-end (with top-level __init__.py sentinel untouched!).
		probeImportSentinel := filepath.Join(tmp, "venv-imported")
		writeFakeMLXModule(t, siteDir, "0.29.1", false, false, false, false, probeImportSentinel)
		if _, err := store.TrustMLXRuntime(ctx, venvPy); err == nil {
			t.Fatal("expected mlx_lm 0.29.1 to be rejected")
		}
		writeFakeMLXModule(t, siteDir, "0.32.2", true, false, false, false, probeImportSentinel)
		if _, err := store.TrustMLXRuntime(ctx, venvPy); err == nil {
			t.Fatal("expected CONFIG_DEFAULTS trust_remote_code=True to be rejected")
		}
		writeFakeMLXModule(t, siteDir, "0.32.2", false, false, true, false, probeImportSentinel)
		if _, err := store.TrustMLXRuntime(ctx, venvPy); err == nil {
			t.Fatal("expected generate trust_remote_code=True to be rejected")
		}
		writeFakeMLXModule(t, siteDir, "0.32.2", false, false, false, true, probeImportSentinel)
		if _, err := store.TrustMLXRuntime(ctx, venvPy); err == nil {
			t.Fatal("expected inline trust_remote_code=True to be rejected")
		}

		// Valid operator-owned 0.32.2 fixture passes!
		writeFakeMLXModule(t, siteDir, "0.32.2", false, false, false, false, probeImportSentinel)
		if _, err := store.TrustMLXRuntime(ctx, venvPy); err != nil {
			t.Fatalf("expected valid operator-owned isolated venv 0.32.2 fixture to pass TrustMLXRuntime, got %v", err)
		}
		rt, err := store.resolveTrustedMLXRuntime(ctx)
		if err != nil {
			t.Fatalf("resolveTrustedMLXRuntime: %v", err)
		}
		if _, statErr := os.Stat(probeImportSentinel); statErr == nil {
			t.Fatal("static -I -S probe imported mlx_lm.__init__.py instead of static AST inspection")
		}
		if rel, rErr := filepath.Rel(rt.SitePackages, rt.Origin); rErr != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("expected module origin %q inside site-packages %q", rt.Origin, rt.SitePackages)
		}
		if rt.Executable != rt.RealExecutable {
			t.Fatalf("expected direct real binary execution (%q), got executable %q", rt.RealExecutable, rt.Executable)
		}

		// Startup & dependency write/path tampering MUST fail pre-launch and NEVER run startup code!
		startupSentinel := filepath.Join(tmp, "startup-executed")
		pthPath := filepath.Join(siteDir, "evil_startup.pth")
		_ = os.WriteFile(pthPath, []byte("import os; open("+`"`+filepath.ToSlash(startupSentinel)+`"`+", 'w').write('pth')\n"), 0o664)
		_ = os.Chmod(pthPath, 0o664)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected group-writable .pth startup file (0664) to fail pre-launch validation")
		}
		// Even operator-owned (0600) import .pth never executes under -I -S, while escaping dir .pth is refused.
		_ = os.Chmod(pthPath, 0o600)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err != nil {
			t.Fatalf("expected -I -S to tolerate benign/ignored 0600 import line without running it, got %v", err)
		}
		if _, statErr := os.Stat(startupSentinel); statErr == nil {
			t.Fatal("-I -S executed .pth startup code!")
		}
		_ = os.WriteFile(pthPath, []byte("../escape-outside\n"), 0o600)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected escaping .pth directory entry to fail pre-launch validation")
		}
		_ = os.Remove(pthPath)

		// sitecustomize.py (both 0664 and 0600) is always refused before Python starts.
		scPath := filepath.Join(siteDir, "sitecustomize.py")
		_ = os.WriteFile(scPath, []byte("open("+`"`+filepath.ToSlash(startupSentinel)+`"`+", 'w').write('sc')\n"), 0o664)
		_ = os.Chmod(scPath, 0o664)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected group-writable sitecustomize.py to fail pre-launch validation")
		}
		_ = os.Chmod(scPath, 0o600)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected sitecustomize.py to fail pre-launch validation")
		}
		if _, statErr := os.Stat(startupSentinel); statErr == nil {
			t.Fatal("sitecustomize.py executed before pre-launch rejection!")
		}
		_ = os.Remove(scPath)

		// Group-writable dependency file fails pre-launch.
		depDir := filepath.Join(siteDir, "dep")
		_ = os.MkdirAll(depDir, 0o700)
		depFile := filepath.Join(depDir, "helper.py")
		_ = os.WriteFile(depFile, []byte("x = 1\n"), 0o664)
		_ = os.Chmod(depFile, 0o664)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected group-writable dependency helper.py (0664) to fail pre-launch check")
		}
		_ = os.RemoveAll(depDir)

		// Tampered pyvenv.cfg (include-system-site-packages = true or 0664) fails pre-launch.
		cfgPath := filepath.Join(venvRoot, "pyvenv.cfg")
		origCfg, _ := os.ReadFile(cfgPath)
		_ = os.WriteFile(cfgPath, []byte(string(origCfg)+"\ninclude-system-site-packages = true\n"), 0o600)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected include-system-site-packages = true in pyvenv.cfg to be rejected")
		}
		_ = os.WriteFile(cfgPath, origCfg, 0o664)
		_ = os.Chmod(cfgPath, 0o664)
		if _, err := store.resolveTrustedMLXRuntime(ctx); err == nil {
			t.Fatal("expected group-writable pyvenv.cfg (0664) to be rejected")
		}
		_ = os.Chmod(cfgPath, 0o600)
		// verifyTrustedStdlibPath accepts an owned symlinked-alias dir inside baseRoot and rejects escaping or 0775 stdlib paths.
		fakeBase := filepath.Join(tmp, "fake-base-root")
		_ = os.MkdirAll(filepath.Join(fakeBase, "lib", "python3.12"), 0o700)
		baseAlias := filepath.Join(tmp, "fake-base-alias")
		if sErr := os.Symlink(fakeBase, baseAlias); sErr == nil {
			if err := verifyTrustedStdlibPath(filepath.Join(baseAlias, "lib", "python3.12"), fakeBase); err != nil {
				t.Fatalf("expected owned symlinked base alias stdlib path to pass, got %v", err)
			}
			otherBase := filepath.Join(tmp, "other-base-root")
			_ = os.MkdirAll(otherBase, 0o700)
			if err := verifyTrustedStdlibPath(filepath.Join(baseAlias, "lib", "python3.12"), otherBase); err == nil {
				t.Fatal("expected stdlib path resolving outside baseRoot to fail")
			}
			_ = os.Chmod(filepath.Join(fakeBase, "lib", "python3.12"), 0o775)
			if err := verifyTrustedStdlibPath(filepath.Join(baseAlias, "lib", "python3.12"), fakeBase); err == nil {
				t.Fatal("expected 0775 stdlib directory to fail")
			}
		}

		// Control remains valid after restoring clean venv!
		if _, err := store.resolveTrustedMLXRuntime(ctx); err != nil {
			t.Fatalf("expected clean control venv to remain valid, got %v", err)
		}
		_ = store.UntrustMLXRuntime()
	}

	// 3. Model tree immutability (group-writable dir/parent/weight rejected vs immutable control), symlinked weights, exclusions, CR/LF/perm, and two-handle locking.
	outsideWeight := filepath.Join(tmp, "outside-secret.safetensors")
	_ = os.WriteFile(outsideWeight, []byte("secret-weights"), 0o600)
	symFileModel := filepath.Join(tmp, "symfile-model")
	_ = os.MkdirAll(symFileModel, 0o700)
	_ = os.WriteFile(filepath.Join(symFileModel, "config.json"), []byte(`{"model_type":"qwen3"}`), 0o600)
	if sErr := os.Symlink(outsideWeight, filepath.Join(symFileModel, "model.safetensors")); sErr == nil {
		if _, err := store.TrustMLXModelDir(symFileModel); err == nil || !strings.Contains(err.Error(), "symlink") {
			t.Fatalf("expected symlinked weight inside model dir to be rejected, got %v", err)
		}
	}

	modelA := filepath.Join(tmp, "model-a")
	modelB := filepath.Join(tmp, "model-b")
	modelC := filepath.Join(tmp, "model-c")
	makeInertModelDir(t, modelA, `{"model_type":"qwen3_5"}`, "", "")
	makeInertModelDir(t, modelB, `{"model_type":"qwen3_5"}`, "", "")
	makeInertModelDir(t, modelC, `{"model_type":"qwen3_5"}`, "", "")
	resA, err := store.TrustMLXModelDir(modelA)
	if err != nil {
		t.Fatal(err)
	}
	resB, err := store.TrustMLXModelDir(modelB)
	if err != nil {
		t.Fatal(err)
	}

	// Immutable control passes, while group-writable directory/parent or writable weight is rejected.
	gwModelParent := filepath.Join(tmp, "gw-model-parent")
	_ = os.MkdirAll(gwModelParent, 0o775)
	_ = os.Chmod(gwModelParent, 0o775)
	gwChildModel := filepath.Join(gwModelParent, "child-model")
	makeInertModelDir(t, gwChildModel, `{"model_type":"qwen3_5"}`, "", "")
	if _, err := store.TrustMLXModelDir(gwChildModel); err == nil {
		t.Fatal("expected model under group-writable 0775 parent to be rejected")
	}
	gwSelfModel := filepath.Join(tmp, "gw-self-model")
	makeInertModelDir(t, gwSelfModel, `{"model_type":"qwen3_5"}`, "", "")
	_ = os.Chmod(gwSelfModel, 0o775)
	if _, err := store.TrustMLXModelDir(gwSelfModel); err == nil {
		t.Fatal("expected group-writable 0775 model dir to be rejected")
	}
	mutableWeightModel := filepath.Join(tmp, "mutable-weight-model")
	makeInertModelDir(t, mutableWeightModel, `{"model_type":"qwen3_5"}`, "", "")
	if _, err := store.TrustMLXModelDir(mutableWeightModel); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(filepath.Join(mutableWeightModel, "model.safetensors"), 0o664)
	if _, err := store.validateTrustedMLXModelDir(mutableWeightModel); err == nil {
		t.Fatal("expected post-trust writable weight file (0664) to be rejected")
	}
	if _, err := store.validateTrustedMLXModelDir(modelB); err != nil {
		t.Fatalf("immutable allowed control modelB should remain valid, got %v", err)
	}

	// Per-file exclusion inside an already trusted model root blocks usage immediately.
	if _, err := store.validateTrustedMLXModelDir(modelA); err != nil {
		t.Fatalf("expected modelA valid before per-file exclude, got %v", err)
	}
	_ = atomicWriteFile(store.ExcludeFile(), []byte(filepath.Join(resA, "model.safetensors")+"\n"), 0o600)
	if _, err := store.validateTrustedMLXModelDir(modelA); err == nil || !strings.Contains(err.Error(), "excluded") {
		t.Fatalf("expected per-file excluded weight rejection, got %v", err)
	}
	_ = os.Remove(store.ExcludeFile())

	// Replaced/redirected trusted entry must fail even if target is a valid directory.
	redirModel := filepath.Join(tmp, "redir-model")
	makeInertModelDir(t, redirModel, `{"model_type":"qwen3_5"}`, "", "")
	if _, err := store.TrustMLXModelDir(redirModel); err != nil {
		t.Fatal(err)
	}
	_ = os.RemoveAll(redirModel)
	if sErr := os.Symlink(modelB, redirModel); sErr == nil {
		if _, err := store.validateTrustedMLXModelDir(redirModel); err == nil {
			t.Fatal("expected redirected symlink trust entry to be rejected")
		}
	}

	// Reject CR/LF/#/trailing whitespace and insecure policy file permissions.
	for _, bad := range []string{modelA + "\n/evil", modelA + "\r", "#comment", " " + modelA} {
		if _, err := store.TrustMLXModelDir(bad); err == nil {
			t.Fatalf("expected ambiguous path %q to be rejected", bad)
		}
	}
	_ = os.Chmod(store.TrustedMLXModelsFile(), 0o644)
	if _, err := store.validateTrustedMLXModelDir(modelA); err == nil || !strings.Contains(err.Error(), "0600") {
		t.Fatalf("expected insecure 0644 trusted_mlx_models.txt rejection, got %v", err)
	}
	_ = os.Chmod(store.TrustedMLXModelsFile(), 0o600)

	// Two-handle locking preserves Untrust revocation against concurrent Trust calls.
	storeB := NewStore(storeDir)
	defer func() { _ = storeB.Close() }()
	unlock, lErr := store.lockStore()
	if lErr != nil {
		t.Fatal(lErr)
	}
	untrustDone := make(chan error, 1)
	go func() {
		untrustDone <- storeB.UntrustMLXModelDir(modelA)
	}()
	select {
	case err := <-untrustDone:
		t.Fatalf("expected storeB.UntrustMLXModelDir to block behind store lock, finished early: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	unlock()
	if err := <-untrustDone; err != nil {
		t.Fatalf("storeB.UntrustMLXModelDir failed: %v", err)
	}
	if _, err := store.TrustMLXModelDir(modelC); err != nil {
		t.Fatalf("store.TrustMLXModelDir(modelC): %v", err)
	}
	if _, err := store.validateTrustedMLXModelDir(modelA); err == nil {
		t.Fatal("revoked modelA was unexpectedly restored after concurrent trust")
	}
	if _, err := store.validateTrustedMLXModelDir(modelB); err != nil {
		t.Fatalf("modelB should stay trusted: %v", err)
	}
	if _, err := store.validateTrustedMLXModelDir(modelC); err != nil {
		t.Fatalf("modelC should be trusted: %v", err)
	}

	// 4. Per-run adapter isolation, DB base_model conflict persistence, strict artifact/permission checks, and base mismatch refusal.
	adaptersBase, err := store.ensurePrivateDir("roles", "erp_accountant", "adapters")
	if err != nil {
		t.Fatal(err)
	}
	pubRun1 := filepath.Join(adaptersBase, "ft_run1")
	_ = os.MkdirAll(pubRun1, 0o700)
	_ = os.WriteFile(filepath.Join(pubRun1, "adapter_config.json"), []byte(`{"rank":8}`), 0o600)
	_ = os.WriteFile(filepath.Join(pubRun1, "adapters.safetensors"), []byte("lora-weights-1"), 0o600)

	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	saveFineTuneRun(ctx, db, FineTuneRun{
		ID: "ft_run1", RoleID: "erp_accountant", Method: "mlx_lora", BaseModel: resB,
		Status: "running", TrainExamples: 5, ValidExamples: 1, DatasetDir: store.RoleDir("erp_accountant"), StartedAt: now,
	})
	saveFineTuneRun(ctx, db, FineTuneRun{
		ID: "ft_run1", RoleID: "erp_accountant", Method: "mlx_lora", BaseModel: resB,
		Status: "completed", TrainExamples: 5, ValidExamples: 1, DatasetDir: store.RoleDir("erp_accountant"),
		ArtifactPath: pubRun1, StartedAt: now, FinishedAt: now,
	})
	runs, err := store.ListFineTuneRuns(ctx, "erp_accountant", 10)
	var foundRun1 *FineTuneRun
	for i := range runs {
		if runs[i].ID == "ft_run1" {
			foundRun1 = &runs[i]
			break
		}
	}
	if err != nil || foundRun1 == nil || foundRun1.BaseModel != resB {
		t.Fatalf("expected saveFineTuneRun ON CONFLICT to persist base_model %q, got %+v", resB, runs)
	}
	saveFineTuneRun(ctx, db, FineTuneRun{
		ID: "ft_run2_failed", RoleID: "erp_accountant", Method: "mlx_lora", BaseModel: resB,
		Status: "failed", Error: "simulated failure", TrainExamples: 5, ValidExamples: 1, StartedAt: now, FinishedAt: now,
	})
	if _, err := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      modelC,
		FineTunedModel: pubRun1,
	}, func(context.Context, string, string, string, float64) (string, error) {
		t.Fatal("chatFn must not execute on base_model mismatch")
		return "", nil
	}); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("expected base_model mismatch rejection, got %v", err)
	}
	if rep, bErr := store.RunThreeWayBenchmark(ctx, BenchmarkOptions{
		RoleID:         "erp_accountant",
		BaseModel:      modelB,
		FineTunedModel: pubRun1,
		MaxSamples:     2,
	}, func(context.Context, string, string, string, float64) (string, error) {
		return "VAT 7% สตางค์ 70000 ledger", nil
	}); bErr != nil || rep.Tracks[1].AdaptationKind != "peft_lora" {
		t.Fatalf("expected survived run1 adapter benchmark to pass with peft_lora, rep=%+v err=%v", rep.Tracks, bErr)
	}

	_ = os.Chmod(filepath.Join(pubRun1, "adapters.safetensors"), 0o644)
	if _, err := store.validateStoreOwnedMLXAdapterDir("erp_accountant", pubRun1); err == nil {
		t.Fatal("expected 0644 artifact file to fail private perm check")
	}
	_ = os.Chmod(filepath.Join(pubRun1, "adapters.safetensors"), 0o600)
	_ = os.Remove(filepath.Join(pubRun1, "adapters.safetensors"))
	if _, err := store.validateStoreOwnedMLXAdapterDir("erp_accountant", pubRun1); err == nil {
		t.Fatal("expected missing adapters.safetensors to fail validation")
	}

	symStoreDir := filepath.Join(tmp, "df-sym-roles")
	_ = os.MkdirAll(symStoreDir, 0o700)
	symStore := NewStore(symStoreDir)
	realOutside := filepath.Join(tmp, "outside-roles")
	_ = os.MkdirAll(filepath.Join(realOutside, "erp_accountant", "adapters", "ft_x"), 0o700)
	_ = os.WriteFile(filepath.Join(realOutside, "erp_accountant", "adapters", "ft_x", "adapter_config.json"), []byte(`{"r":8}`), 0o600)
	_ = os.WriteFile(filepath.Join(realOutside, "erp_accountant", "adapters", "ft_x", "adapters.safetensors"), []byte("w"), 0o600)
	if err := os.Symlink(realOutside, filepath.Join(symStoreDir, "roles")); err == nil {
		if _, err := symStore.validateStoreOwnedMLXAdapterDir("erp_accountant", filepath.Join(symStoreDir, "roles", "erp_accountant", "adapters", "ft_x")); err == nil || !strings.Contains(err.Error(), "non-symlink") {
			t.Fatalf("expected symlinked roles ancestor rejection, got %v", err)
		}
	}
}

func TestMLXBaseStdlibAndSymlinkHopTrust(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	tmp := makePrivateTestDir(t)
	storeDir := filepath.Join(tmp, "df-hop-stdlib")
	_ = os.MkdirAll(storeDir, 0o700)
	store := NewStore(storeDir)
	defer func() { _ = store.Close() }()

	outsideFile := filepath.Join(tmp, "outside.py")
	if err := os.WriteFile(outsideFile, []byte("x = 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Build a synthetic base Python tree with stdlib/archive/native files and an inert sentinel executable.
	synthBase := filepath.Join(tmp, "synth-base")
	synthBinDir := filepath.Join(synthBase, "bin")
	synthLibDir := filepath.Join(synthBase, "lib")
	synthStdlibDir := filepath.Join(synthLibDir, "python3.12")
	synthDynDir := filepath.Join(synthStdlibDir, "lib-dynload")
	synthPkgCfg := filepath.Join(synthLibDir, "pkgconfig")
	for _, d := range []string{synthBinDir, synthDynDir, synthPkgCfg} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	sentinel := filepath.Join(tmp, "base-py-executed")
	synthBasePy := filepath.Join(synthBinDir, "python3.12")
	sh := "#!/bin/sh\necho executed > " + sentinel + "\nexit 0\n"
	if err := os.WriteFile(synthBasePy, []byte(sh), 0o700); err != nil {
		t.Fatal(err)
	}
	osPy := filepath.Join(synthStdlibDir, "os.py")
	dynMod := filepath.Join(synthDynDir, "_mod.so")
	zipArchive := filepath.Join(synthLibDir, "python312.zip")
	pkgCfgTarget := filepath.Join(synthPkgCfg, "python-3.12.pc")
	fwBinary := filepath.Join(synthBase, "Python3")
	sharedPkgDir := filepath.Join(synthLibDir, "shared_pkg")
	if err := os.MkdirAll(sharedPkgDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sharedOkPy := filepath.Join(sharedPkgDir, "ok.py")
	for fp, body := range map[string]string{
		osPy:         "# stdlib stub\n",
		dynMod:       "ELF/MachO stub",
		zipArchive:   "PK\x05\x06" + strings.Repeat("\x00", 18),
		pkgCfgTarget: "Name: Python\n",
		fwBinary:     "Mach-O stub",
		sharedOkPy:   "VALUE = 1\n",
	} {
		if err := os.WriteFile(fp, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("python-3.12.pc", filepath.Join(synthPkgCfg, "python3.pc")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../Python3", filepath.Join(synthLibDir, "libpython3.12.dylib")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../shared_pkg", filepath.Join(synthStdlibDir, "alias_pkg")); err != nil {
		t.Fatal(err)
	}
	if err := validateTrustedBasePythonTree(synthBase); err != nil {
		t.Fatalf("expected clean synthetic base tree with in-lib dir symlink and in-root file symlink to pass, got %v", err)
	}

	makeSynthVenv := func(name, pyTarget string) string {
		t.Helper()
		vRoot := filepath.Join(tmp, name)
		vBin := filepath.Join(vRoot, "bin")
		vSite := filepath.Join(vRoot, "lib", "python3.12", "site-packages")
		_ = os.MkdirAll(vBin, 0o700)
		_ = os.MkdirAll(vSite, 0o700)
		writeFakeMLXModule(t, vSite, "0.32.2", false, false, false, false, "")
		cfg := "home = " + synthBinDir + "\ninclude-system-site-packages = false\n"
		if err := os.WriteFile(filepath.Join(vRoot, "pyvenv.cfg"), []byte(cfg), 0o600); err != nil {
			t.Fatal(err)
		}
		pyLink := filepath.Join(vBin, "python3")
		if err := os.Symlink(pyTarget, pyLink); err != nil {
			t.Fatal(err)
		}
		return pyLink
	}

	assertNoChildExec := func(label string) {
		t.Helper()
		if _, err := os.Stat(sentinel); err == nil {
			t.Fatalf("%s: sentinel executable ran before pre-launch refusal", label)
		}
	}

	synthVenvPy := makeSynthVenv("synth-venv", synthBasePy)
	if resolved, _, _, err := validateTrustedVenvBeforeLaunch(synthVenvPy); err != nil || resolved != synthBasePy {
		t.Fatalf("expected clean synth venv to pass pre-launch validation (%q), got resolved=%q err=%v", synthBasePy, resolved, err)
	}

	// 1. Pre-launch base stdlib, native extension, zip archive, and escaping symlink checks refuse BEFORE launch.
	for _, tc := range []struct {
		name    string
		corrupt func()
		restore func()
	}{
		{
			name:    "group-writable stdlib .py",
			corrupt: func() { _ = os.Chmod(osPy, 0o664) },
			restore: func() { _ = os.Chmod(osPy, 0o600) },
		},
		{
			name:    "group-writable native .so",
			corrupt: func() { _ = os.Chmod(dynMod, 0o664) },
			restore: func() { _ = os.Chmod(dynMod, 0o600) },
		},
		{
			name:    "group-writable stdlib .zip",
			corrupt: func() { _ = os.Chmod(zipArchive, 0o664) },
			restore: func() { _ = os.Chmod(zipArchive, 0o600) },
		},
		{
			name:    "escaping symlink inside base lib",
			corrupt: func() { _ = os.Symlink(outsideFile, filepath.Join(synthStdlibDir, "escape.py")) },
			restore: func() { _ = os.Remove(filepath.Join(synthStdlibDir, "escape.py")) },
		},
		{
			name:    "writable child inside clean in-lib dir symlink target",
			corrupt: func() { _ = os.Chmod(sharedOkPy, 0o664) },
			restore: func() { _ = os.Chmod(sharedOkPy, 0o600) },
		},
		{
			name: "sibling dir symlink outside scanned lib with writable child",
			corrupt: func() {
				sibDir := filepath.Join(synthBase, "sibling_pkg")
				_ = os.MkdirAll(sibDir, 0o700)
				_ = os.WriteFile(filepath.Join(sibDir, "evil.py"), []byte("pwned = True\n"), 0o664)
				_ = os.Chmod(filepath.Join(sibDir, "evil.py"), 0o664)
				_ = os.Symlink("../../sibling_pkg", filepath.Join(synthStdlibDir, "linked_sibling"))
			},
			restore: func() {
				_ = os.Remove(filepath.Join(synthStdlibDir, "linked_sibling"))
				_ = os.RemoveAll(filepath.Join(synthBase, "sibling_pkg"))
			},
		},
	} {
		tc.corrupt()
		if err := validateTrustedBasePythonTree(synthBase); err == nil {
			tc.restore()
			t.Fatalf("%s: expected validateTrustedBasePythonTree to fail", tc.name)
		}
		if _, err := store.TrustMLXRuntime(ctx, synthVenvPy); err == nil {
			tc.restore()
			t.Fatalf("%s: expected TrustMLXRuntime to fail before launch", tc.name)
		}
		assertNoChildExec(tc.name)
		tc.restore()
	}
	if _, _, _, err := validateTrustedVenvBeforeLaunch(synthVenvPy); err != nil {
		t.Fatalf("expected restored synth venv control to pass, got %v", err)
	}

	// 2. Intermediate symlink hop validation against trusted final target (both inert sentinel and real Python).
	gwHopDir := filepath.Join(tmp, "gw-hop-dir")
	_ = os.MkdirAll(gwHopDir, 0o775)
	_ = os.Chmod(gwHopDir, 0o775)
	midBadPy := filepath.Join(gwHopDir, "mid-python")
	if err := os.Symlink(synthBasePy, midBadPy); err != nil {
		t.Fatal(err)
	}
	badHopVenvPy := makeSynthVenv("bad-hop-venv", midBadPy)
	if _, err := resolveTrustedPathHops(badHopVenvPy, trustedPathExecFile); err == nil {
		t.Fatal("expected resolveTrustedPathHops to refuse group-writable intermediate hop directory")
	}
	if _, err := store.TrustMLXRuntime(ctx, badHopVenvPy); err == nil {
		t.Fatal("expected TrustMLXRuntime to refuse group-writable intermediate symlink hop")
	}
	assertNoChildExec("gw intermediate symlink hop")

	gwDirHop := filepath.Join(tmp, "gw-dir-hop")
	_ = os.MkdirAll(gwDirHop, 0o775)
	_ = os.Chmod(gwDirHop, 0o775)
	midBadBase := filepath.Join(gwDirHop, "mid-base")
	if err := os.Symlink(synthBase, midBadBase); err != nil {
		t.Fatal(err)
	}
	badDirHopVenvPy := makeSynthVenv("bad-dir-hop-venv", filepath.Join(midBadBase, "bin", "python3.12"))
	if _, err := resolveTrustedPathHops(badDirHopVenvPy, trustedPathExecFile); err == nil {
		t.Fatal("expected resolveTrustedPathHops to refuse group-writable intermediate directory symlink hop")
	}
	if _, err := store.TrustMLXRuntime(ctx, badDirHopVenvPy); err == nil {
		t.Fatal("expected TrustMLXRuntime to refuse group-writable intermediate directory symlink hop")
	}
	assertNoChildExec("gw intermediate dir symlink hop")

	okHopDir := filepath.Join(tmp, "ok-hop-dir")
	_ = os.MkdirAll(okHopDir, 0o700)
	midOkPy := filepath.Join(okHopDir, "mid-python")
	if err := os.Symlink(synthBasePy, midOkPy); err != nil {
		t.Fatal(err)
	}
	okHopVenvPy := makeSynthVenv("ok-hop-venv", midOkPy)
	if res, err := resolveTrustedPathHops(okHopVenvPy, trustedPathExecFile); err != nil || res != synthBasePy {
		t.Fatalf("expected clean 0700 intermediate hop to resolve to %q, got %q err=%v", synthBasePy, res, err)
	}
	if res, _, _, err := validateTrustedVenvBeforeLaunch(okHopVenvPy); err != nil || res != synthBasePy {
		t.Fatalf("expected clean 0700 intermediate hop venv to pass pre-launch check (%q), got %q err=%v", synthBasePy, res, err)
	}

	if basePy := findCleanBasePythonForTest(t); basePy != "" {
		realBasePy, rErr := resolveTrustedPathHops(basePy, trustedPathExecFile)
		if rErr != nil {
			t.Fatalf("resolve real base python %s: %v", basePy, rErr)
		}
		buildRealHopVenv := func(name, hopTarget string) (string, string) {
			vRoot := filepath.Join(tmp, name)
			if err := exec.CommandContext(ctx, realBasePy, "-m", "venv", "--without-pip", vRoot).Run(); err != nil {
				t.Fatalf("create venv %s: %v", name, err)
			}
			_ = filepath.Walk(vRoot, func(p string, info os.FileInfo, wErr error) error {
				if wErr == nil {
					if info.IsDir() {
						_ = os.Chmod(p, 0o700)
					} else if info.Mode().IsRegular() {
						_ = os.Chmod(p, info.Mode().Perm()&^0o022)
					}
				}
				return nil
			})
			sites, _ := filepath.Glob(filepath.Join(vRoot, "lib", "python*", "site-packages"))
			if len(sites) != 1 {
				t.Fatalf("expected single site-packages in %s, got %v", vRoot, sites)
			}
			writeFakeMLXModule(t, sites[0], "0.32.2", false, false, false, false, "")
			existing, _ := filepath.Glob(filepath.Join(vRoot, "bin", "python*"))
			for _, ep := range existing {
				_ = os.Remove(ep)
			}
			pyLink := filepath.Join(vRoot, "bin", "python3")
			if err := os.Symlink(hopTarget, pyLink); err != nil {
				t.Fatal(err)
			}
			return vRoot, pyLink
		}

		midRealBad := filepath.Join(gwHopDir, "mid-real-python")
		if err := os.Symlink(realBasePy, midRealBad); err != nil {
			t.Fatal(err)
		}
		_, realBadPy := buildRealHopVenv("real-bad-hop", midRealBad)
		if _, err := store.TrustMLXRuntime(ctx, realBadPy); err == nil {
			t.Fatalf("expected TrustMLXRuntime to refuse 0775 intermediate hop leading to trusted %s", realBasePy)
		}

		midRealOk := filepath.Join(okHopDir, "mid-real-python")
		if err := os.Symlink(realBasePy, midRealOk); err != nil {
			t.Fatal(err)
		}
		okVenvRoot, realOkPy := buildRealHopVenv("real-ok-hop", midRealOk)
		if _, err := store.TrustMLXRuntime(ctx, realOkPy); err != nil {
			t.Fatalf("expected clean multi-hop venv to pass TrustMLXRuntime, got %v", err)
		}
		rt, err := store.resolveTrustedMLXRuntime(ctx)
		if err != nil {
			t.Fatalf("resolveTrustedMLXRuntime on clean multi-hop venv: %v", err)
		}
		if rt.Executable != realBasePy || rt.RealExecutable != realBasePy {
			t.Fatalf("expected direct execution of real binary %q, got executable=%q real=%q", realBasePy, rt.Executable, rt.RealExecutable)
		}
		if rel, rErr := filepath.Rel(okVenvRoot, rt.SitePackages); rErr != nil || strings.HasPrefix(rel, "..") {
			t.Fatalf("expected explicit site-packages %q inside %q", rt.SitePackages, okVenvRoot)
		}
	}
}

// atomicWriteFile writes test fixtures directly; production writes go through phiguard.WriteFile.
func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".df-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// allFTS is both search tables: owner-only text (sessions, task memory) lives in gv_fts_owner,
// so a leak check on gv_fts alone would pass without looking at it.
const allFTS = `(SELECT * FROM gv_fts UNION ALL SELECT * FROM gv_fts_owner)`
