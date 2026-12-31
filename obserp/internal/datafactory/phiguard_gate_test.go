package datafactory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// gatePatientID is a valid Thai national ID with no label, so Redact leaves it and only the gate can stop it.
const gatePatientID = "1101700230708"

func TestPatientDataGateOnLogExportAndRoleDataset(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()

	_, err := store.Log("mcp-client", "ผู้ป่วยเลข "+gatePatientID+" ค้างชำระเท่าไร", "ยอดค้างชำระ 1,200 บาท", "")
	if !errors.Is(err, phiguard.ErrBlocked) {
		t.Errorf("factory_log with a patient ID: err = %v, want phiguard.ErrBlocked", err)
	}
	if _, statErr := os.Stat(filepath.Join(store.SessionsDir(), "mcp-client")); !os.IsNotExist(statErr) {
		t.Errorf("a refused factory_log still wrote a session (stat err = %v)", statErr)
	}
	if _, err := store.Log("mcp-client", "คำนวณ VAT 7% สำหรับยอด 10000 บาท", "VAT 700 บาท รวม 10700 บาท", ""); err != nil {
		t.Fatalf("factory_log of a clean turn: %v", err)
	}

	// Save holds a session with patient data.
	ts := "2026-12-07T09:00:00Z"
	msgs := []ParsedMessage{
		{Role: "user", Text: "ช่วยสรุปยอดค้างชำระของผู้ป่วย " + gatePatientID + " สำหรับออกใบแจ้งหนี้เดือนนี้ พร้อมคำนวณ VAT ภาษีมูลค่าเพิ่ม 7%", TS: &ts},
		{Role: "assistant", Text: "ยอดค้างชำระรวม 12,500 บาท ยังไม่รวม VAT ภาษีมูลค่าเพิ่ม", TS: &ts},
		{Role: "user", Text: "หัก ณ ที่จ่าย 3% สำหรับค่าบริการทำความสะอาด คิดจากฐานก่อน VAT หรือฐานรวม VAT แล้ว ช่วยอธิบายเป็นสตางค์", TS: &ts},
		{Role: "assistant", Text: "คิดจากฐานก่อน VAT เช่น ค่าบริการ 10,000 บาท หัก 3% = 30000 สตางค์", TS: &ts},
	}
	if _, err := store.Save("claude-code", "billing-1", msgs); !IsHeldPatientData(err) {
		t.Fatalf("Save kept a patient session: %v", err)
	}
	// A session file written before the gate existed must still stay out of every dataset.
	var legacy []byte
	for _, m := range msgs {
		line, _ := json.Marshal(Record{Source: "claude-code", Session: "billing-1", Role: m.Role, Text: m.Text, TS: m.TS})
		legacy = append(append(legacy, line...), '\n')
	}
	_ = os.MkdirAll(filepath.Join(store.SessionsDir(), "claude-code"), 0o700)
	if err := os.WriteFile(filepath.Join(store.SessionsDir(), "claude-code", "billing-1.jsonl"), legacy, 0o600); err != nil {
		t.Fatal(err)
	}

	res, err := store.Export()
	if err != nil {
		t.Fatalf("Export: %v", err)
	}
	train, _ := os.ReadFile(res.TrainFile)
	if strings.Contains(string(train), gatePatientID) || !strings.Contains(string(train), "หัก ณ ที่จ่าย") || res.PatientData != 1 {
		t.Errorf("export kept the patient pair or lost the clean one (patient_data=%d):\n%s", res.PatientData, train)
	}

	ds, err := store.BuildRoleDataset(context.Background(), "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset: %v", err)
	}
	trainRaw, _ := os.ReadFile(ds.TrainFile)
	validRaw, _ := os.ReadFile(ds.ValidFile)
	if all := string(trainRaw) + string(validRaw); strings.Contains(all, gatePatientID) || !strings.Contains(all, "หัก ณ ที่จ่าย") || ds.PatientData != 1 {
		t.Errorf("role dataset kept the patient pair or lost the clean one (patient_data=%d):\n%s", ds.PatientData, all)
	}
}

// An OCR row and a task memory stored before the gate reach the role dataset through Redact, which now
// masks a bare ID. Check reads them first, so each is left out whole and counted, never kept masked.
func TestRoleDatasetChecksLegacyOCRAndTaskMemoryBeforeRedact(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	_ = os.MkdirAll(store.OCRDir(), 0o700)
	writeJSONL(t, filepath.Join(store.OCRDir(), "legacy.jsonl"), []any{
		map[string]any{"image": "a.png", "text": "ใบเสร็จผู้ป่วย " + gatePatientID + " ค่ายา 90.00 บาท", "split": "train"},
		map[string]any{"image": "b.png", "text": "ใบเสร็จค่ายา 128.50 บาท ร้านมะลิ VAT 7%", "split": "train"},
	})
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO gv_nodes(id, kind, label, path, source, content, summary, updated_at)
		VALUES ('tm:legacy', 'task_memory', 'สรุปยอดค้างชำระ VAT', '', 'task', ?, 'mem', '2026-12-07T09:00:00Z')`,
		"ผู้ป่วย "+gatePatientID+" ค้างชำระ VAT 7% รวม 1,284 บาท"); err != nil {
		t.Fatal(err)
	}

	ds, err := store.BuildRoleDataset(ctx, "erp_accountant")
	if err != nil {
		t.Fatalf("BuildRoleDataset: %v", err)
	}
	trainRaw, _ := os.ReadFile(ds.TrainFile)
	validRaw, _ := os.ReadFile(ds.ValidFile)
	all := string(trainRaw) + string(validRaw)
	if strings.Contains(all, gatePatientID) || strings.Contains(all, "[REDACTED_ID]") || !strings.Contains(all, "ร้านมะลิ") || ds.PatientData != 2 {
		t.Errorf("role dataset kept a legacy patient row or lost the clean one (patient_data=%d):\n%s", ds.PatientData, all)
	}
}

// An OCR manifest pairs an image with its text, and the image shows what the text says.
// A record whose text carries patient data is left out whole and counted. Redact alone
// would keep this unlabelled ID.
func TestOCRImportLeavesOutPatientRecords(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	dir := safeTempDir(t)
	for _, img := range []string{"receipt.png", "card.png"} {
		if err := os.WriteFile(filepath.Join(dir, img), []byte("png"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeJSONL(t, filepath.Join(dir, "manifest.jsonl"), []any{
		map[string]any{"image": "receipt.png", "text": "ใบเสร็จค่ายา 128.50 บาท ร้านมะลิ"},
		map[string]any{"image": "card.png", "text": "สมชาย ใจดี " + gatePatientID},
	})
	res, err := store.AddOCR(dir)
	if err != nil {
		t.Fatalf("AddOCR: %v", err)
	}
	out, _ := os.ReadFile(res.OutputFile)
	if got := string(out); res.Total != 1 || res.PatientData != 1 || strings.Contains(got, gatePatientID) || strings.Contains(got, "card.png") || !strings.Contains(got, "ร้านมะลิ") {
		t.Errorf("OCR import kept the patient record or lost the receipt (total=%d patient_data=%d):\n%s", res.Total, res.PatientData, got)
	}
}

func TestPipelineSkipsAndCountsPatientFiles(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	defer func() { _ = store.Close() }()
	proj := filepath.Join(tmp, "home", "clinic-notes")
	_ = os.MkdirAll(proj, 0o755)
	_ = os.WriteFile(filepath.Join(proj, "intake.txt"), []byte("ใบนัด ผู้ป่วยเลขบัตร "+gatePatientID+" มาตรวจ"), 0o600)
	_ = os.WriteFile(filepath.Join(proj, "policy.txt"), []byte("นโยบายการล้างมือ 5 ขั้นตอน"), 0o600)
	ctx := context.Background()
	if err := store.BindWorkspace(ctx, "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
		t.Fatalf("BindWorkspace: %v", err)
	}
	if _, err := store.ConfirmWorkspaceRoots(ctx, []string{proj}); err != nil {
		t.Fatalf("ConfirmWorkspaceRoots: %v", err)
	}
	run, err := store.RunWorkflowPipeline(ctx, PipelineOptions{Roots: []string{proj}, IncludeDisk: true})
	if err != nil {
		t.Fatalf("RunWorkflowPipeline: %v", err)
	}
	if run.SkippedPatientData != 1 {
		t.Fatalf("SkippedPatientData = %d, want 1", run.SkippedPatientData)
	}
	runs, err := store.ListPipelineRuns(ctx, 1)
	if err != nil || len(runs) != 1 || runs[0].SkippedPatientData != 1 {
		t.Fatalf("stored run count wrong: err=%v", err)
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	var n int
	if err := db.QueryRow(`SELECT count(*) FROM gv_nodes WHERE label LIKE '%intake%' OR content LIKE '%' || ? || '%'`, gatePatientID).Scan(&n); err != nil || n != 0 {
		t.Fatalf("held file was indexed: n=%d err=%v", n, err)
	}
}

func TestImportBytesSkipsPatientConversations(t *testing.T) {
	store := NewStore(filepath.Join(safeTempDir(t), "df"))
	defer func() { _ = store.Close() }()
	conv := func(id, text string) map[string]any {
		return map[string]any{"conversation_id": id, "mapping": map[string]any{
			"n1": map[string]any{"message": map[string]any{
				"author": map[string]any{"role": "user"}, "content": map[string]any{"parts": []any{text}}, "create_time": 1700000000,
			}},
		}}
	}
	raw, _ := json.Marshal([]any{conv("ok-1", "Explain Thai VAT 7% on invoices"), conv("held-1", "ผู้ป่วยเลขบัตร "+gatePatientID+" นัดตรวจ")})
	imp, err := store.ImportBytes("conversations.json", raw)
	if err != nil || imp.Imported != 1 || imp.SkippedPatientData != 1 {
		t.Fatalf("ImportBytes = (%+v, %v), want 1 imported and 1 held", imp, err)
	}
	_ = filepath.WalkDir(store.Root, func(p string, d os.DirEntry, _ error) error {
		if d != nil && !d.IsDir() {
			if b, _ := os.ReadFile(p); strings.Contains(string(b), gatePatientID) {
				t.Errorf("held conversation reached %s", filepath.Base(p))
			}
		}
		return nil
	})
}

func TestCollectAndLogHoldNamesAndBirthDates(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "df"))
	defer func() { _ = store.Close() }()
	home := filepath.Join(tmp, "home")
	held := []string{"ผู้ป่วย นายสมมุติ ทดสอบดี มาตรวจ", "patient DOB 1980-02-29 follow-up"}
	for i, text := range append(held, "นโยบายการล้างมือ 5 ขั้นตอน") {
		writeJSONL(t, filepath.Join(home, ".gemini/tmp/x/chats", fmt.Sprintf("g%d.jsonl", i)), []any{
			map[string]any{"sessionId": fmt.Sprintf("g%d", i)},
			map[string]any{"type": "user", "content": []any{map[string]any{"text": text}}},
			map[string]any{"type": "gemini", "content": "ok"},
		})
	}
	col, err := store.Collect(home)
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	skipped, updated := 0, 0
	for _, s := range col.Sources {
		skipped += s.SkippedPatientData
		updated += s.Updated
	}
	if skipped != 2 || updated != 1 {
		t.Fatalf("collect skipped %d updated %d, want 2 and 1", skipped, updated)
	}
	for _, text := range held {
		if _, err := store.Log("manual", text, "ok", ""); !errors.Is(err, phiguard.ErrBlocked) {
			t.Fatalf("Log kept a held turn: %v", err)
		}
	}
	_ = filepath.WalkDir(store.Root, func(p string, d os.DirEntry, _ error) error {
		if d == nil || d.IsDir() {
			return nil
		}
		raw, _ := os.ReadFile(p)
		for _, s := range []string{"สมมุติ", "1980-02-29"} {
			if strings.Contains(string(raw), s) {
				t.Errorf("held text in %s", filepath.Base(p))
			}
		}
		return nil
	})
}
