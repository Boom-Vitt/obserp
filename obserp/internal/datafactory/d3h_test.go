package datafactory

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// Class D (D3h): a web export attachment the importer does not store is counted in media_not_saved, which
// shows the Thai notice, never dropped silently. Every form: ChatGPT non-text parts (images, audio, files),
// Claude.ai attachments (with or without extracted text), files and content blocks. Must-pass: text alone
// counts nothing.
func TestWebExportAttachmentsAreCounted(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	chatgpt := func(parts ...any) map[string]any {
		return map[string]any{"conversation_id": "c1", "mapping": map[string]any{"n1": map[string]any{"message": map[string]any{
			"author": map[string]any{"role": "user"}, "create_time": 1.0,
			"content": map[string]any{"content_type": "multimodal_text", "parts": parts},
		}}}}
	}
	// D3i class A (Codex r7: ChatGPT metadata.attachments were not counted): an attachment only listed in the
	// message metadata counts once, unless a media part already counted it.
	chatgptMeta := func(attachments int, parts ...any) map[string]any {
		c := chatgpt(parts...)
		var atts []any
		for i := range attachments {
			atts = append(atts, map[string]any{"id": "file-" + string(rune('a'+i)), "name": "slip.png"})
		}
		c["mapping"].(map[string]any)["n1"].(map[string]any)["message"].(map[string]any)["metadata"] = map[string]any{"attachments": atts}
		return c
	}
	claudeAI := func(m map[string]any) map[string]any {
		m["sender"], m["created_at"] = "human", "2026-12-01T00:00:00Z"
		if _, ok := m["text"]; !ok {
			m["text"] = "ดูไฟล์นี้"
		}
		return map[string]any{"uuid": "c2", "chat_messages": []any{m}}
	}
	for _, c := range []struct {
		name string
		conv map[string]any
		want int
	}{
		{"chatgpt text only", chatgpt("ดูไฟล์นี้"), 0},
		{"chatgpt image", chatgpt("ดูไฟล์นี้", map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "file-service://f1"}), 1},
		{"chatgpt image audio file", chatgpt(map[string]any{"content_type": "image_asset_pointer"}, "x",
			map[string]any{"content_type": "audio_asset_pointer"}, map[string]any{"name": "HN-651187.pdf"}), 3},
		{"chatgpt null part", chatgpt("ดูไฟล์นี้", nil), 0},
		{"chatgpt metadata attachment", chatgptMeta(1, "ดูไฟล์นี้"), 1},
		{"chatgpt metadata attachments", chatgptMeta(2, "ดูไฟล์นี้"), 2},
		{"chatgpt image and its attachment", chatgptMeta(1, "ดูไฟล์นี้", map[string]any{"content_type": "image_asset_pointer", "asset_pointer": "file-service://file-a"}), 1},
		{"chatgpt no attachments", chatgptMeta(0, "ดูไฟล์นี้"), 0},
		{"claude.ai text only", claudeAI(map[string]any{}), 0},
		{"claude.ai attachment", claudeAI(map[string]any{"attachments": []any{
			map[string]any{"file_name": "slip.txt", "extracted_content": "Patient name John Smith"}}}), 1},
		{"claude.ai files", claudeAI(map[string]any{"files": []any{
			map[string]any{"file_name": "a.png"}, map[string]any{"file_name": "b.pdf"}}}), 2},
		{"claude.ai attachment and file", claudeAI(map[string]any{"attachments": []any{map[string]any{"file_name": "x.csv"}},
			"files": []any{map[string]any{"file_name": "a.png"}}}), 2},
		{"claude.ai content image", claudeAI(map[string]any{"text": "", "content": []any{
			map[string]any{"type": "text", "text": "ดูไฟล์นี้"}, map[string]any{"type": "image"}}}), 1},
	} {
		source, sid, msgs, ok := parseWebConversation(c.conv)
		if !ok {
			t.Fatalf("%s: not parsed", c.name)
		}
		n, notSaved, err := store.saveLocked(context.Background(), source, sid+c.name, msgs)
		if err != nil || n != 1 || notSaved != c.want {
			t.Errorf("%s: n=%d notSaved=%d want %d err=%v", c.name, n, notSaved, c.want, err)
		}
	}
	// D3i class A: an import of attachments only is counted for the Thai notice, not refused as an unknown format.
	for _, c := range []struct {
		name    string
		conv    map[string]any
		media   int
		wantErr bool
	}{
		{"chatgpt metadata attachment only", chatgptMeta(1, ""), 1, false},
		{"chatgpt image only", chatgpt(map[string]any{"content_type": "image_asset_pointer"}), 1, false},
		{"claude.ai file only", claudeAI(map[string]any{"text": "", "files": []any{map[string]any{"file_name": "a.png"}}}), 1, false},
		{"unknown format", map[string]any{"title": "x"}, 0, true},
	} {
		imp := NewStore(safeTempDir(t))
		raw, _ := json.Marshal([]any{c.conv})
		res, err := imp.ImportBytes("conversations.json", raw)
		if (err != nil) != c.wantErr || res.MediaNotSaved != c.media {
			t.Errorf("import %s: media=%d want %d err=%v", c.name, res.MediaNotSaved, c.media, err)
		}
		_ = imp.Close()
	}
}

// Class B (D3h): role keywords are stored together as one JSON list, so the gate reads them together, as
// stored: ["HN","651187"] holds a hospital number though neither keyword does. Every blocked row split into
// keywords is refused; every allowed row as a keyword is stored.
func TestRoleKeywordsAreReadAsStored(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	role := func(kw ...string) CreateRoleInput {
		return CreateRoleInput{ID: "sales_helper", Name: "ผู้ช่วยขาย", SystemPrompt: "ตอบเรื่องบัญชี", FilterKeywords: kw}
	}
	for _, row := range phiguardtest.Blocked() {
		if _, err := store.UpsertBotRole(ctx, role(strings.Fields(row.Text)...)); !errors.Is(err, phiguard.ErrBlocked) {
			t.Errorf("keywords %q stored (%s): err %v", strings.Fields(row.Text), row.Name, err)
		}
	}
	for _, row := range phiguardtest.AllowedInJSON() {
		if _, err := store.UpsertBotRole(ctx, role(row.Text, "ยอดขาย")); err != nil {
			t.Errorf("keyword %q refused (%s): %v", row.Text, row.Name, err)
		}
	}
}

// Class B (D3h): a folder named after patient data is never stored as a graph node, never sent to the
// embedder and is counted in skipped_patient_data. Must-pass: an allowed folder name is stored as before.
func TestGraphFolderNamesAreScreened(t *testing.T) {
	base, n := safeTempDir(t), 0 // a subtest's own TempDir is named after the row, so it would hold the ID
	run := func(t *testing.T, folder string) (stored int, sent []string, skipped int) {
		n++
		root := filepath.Join(base, fmt.Sprintf("case%d", n), "root")
		store := NewStore(filepath.Join(base, fmt.Sprintf("case%d", n), "store"))
		t.Cleanup(func() { _ = store.Close() })
		if err := os.MkdirAll(filepath.Join(root, folder), 0o700); err != nil {
			t.Skipf("folder name not allowed here: %v", err)
		}
		if err := os.WriteFile(filepath.Join(root, folder, "keep.md"), []byte("fixture"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := store.BindWorkspace(t.Context(), "31daf87d-324c-4947-ae92-a315bff6e9cc"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.ConfirmWorkspaceRoots(t.Context(), []string{root}); err != nil {
			t.Fatal(err)
		}
		embed := func(_ context.Context, texts []string) ([][]float32, string, bool) {
			sent = append(sent, texts...)
			vecs := make([][]float32, len(texts))
			for i := range vecs {
				vecs[i] = []float32{1, 0, 0}
			}
			return vecs, "stub", true
		}
		r, err := store.RunWorkflowPipeline(t.Context(), PipelineOptions{Roots: []string{root}, IncludeDisk: true, Embedder: embed})
		if err != nil {
			t.Fatal(err)
		}
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT count(*) FROM gv_nodes WHERE kind IN ('folder','community')`).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		return stored, sent, r.SkippedPatientData
	}
	for _, row := range phiguardtest.Blocked() {
		if strings.ContainsAny(row.Text, "/\x00") || row.Text == "" {
			continue
		}
		t.Run("blocked/"+row.Name, func(t *testing.T) {
			stored, sent, skipped := run(t, row.Text)
			if stored != 0 || skipped == 0 {
				t.Errorf("folder %q: stored=%d skipped=%d", row.Text, stored, skipped)
			}
			for _, s := range sent {
				if phiguard.Check(phiguard.Field{Name: "embed", Text: s}) != nil {
					t.Errorf("embedder got %q", s)
				}
			}
		})
	}
	for _, row := range phiguardtest.Allowed() {
		if strings.ContainsAny(row.Text, "/\x00") || strings.TrimSpace(row.Text) == "" || strings.HasPrefix(row.Text, ".") {
			continue
		}
		t.Run("allowed/"+row.Name, func(t *testing.T) {
			if stored, _, skipped := run(t, row.Text); stored == 0 || skipped != 0 {
				t.Errorf("folder %q: stored=%d skipped=%d", row.Text, stored, skipped)
			}
		})
	}
}

// D3h: generated IDs go into screened rows (pipeline, benchmark, task, fine-tune), so none may read as a
// national ID. A millisecond timestamp is 13 digits and passes the ID checksum about one time in ten.
func TestUniqueIDsNeverReadAsPatientData(t *testing.T) {
	for i := range 5000 {
		if id := newUniqueID("pipe"); holdsPatientData(id) {
			t.Fatalf("id %d %q refused", i, id)
		}
		time.Sleep(time.Microsecond * 200)
	}
}

// Class S (D3h): a long-term task sends and stores only text the gate passes. A goal or a model reply
// that holds patient data is refused or held back, and the run ends failed or completed, never left
// running. Allowed rows complete.
func TestTaskTextIsScreenedBeforeSendAndStore(t *testing.T) {
	// One store per case: evidence from earlier cases would join into the next prompt.
	base := safeTempDir(t)
	ctx := context.Background()
	n := 0
	run := func(t *testing.T, goal, reply string) (LongTermTask, error) {
		t.Helper()
		n++
		store := NewStore(filepath.Join(base, fmt.Sprintf("case%d", n)))
		defer func() { _ = store.Close() }()
		db, err := store.openGraphDB()
		if err != nil {
			t.Fatal(err)
		}
		return runTaskScreened(t, ctx, store, db, goal, reply)
	}
	for _, row := range phiguardtest.Blocked() {
		t.Run(row.Name, func(t *testing.T) {
			if _, err := run(t, "review "+row.Text, "ok"); err != nil && !errors.Is(err, phiguard.ErrBlocked) {
				t.Fatalf("goal: %v", err)
			}
			task, err := run(t, "review the ledger", "finding: "+row.Text)
			if err != nil && !errors.Is(err, phiguard.ErrBlocked) {
				t.Fatalf("reply: %v", err)
			}
			if task.Status != "completed" && task.Status != "failed" {
				t.Fatalf("reply left the task %q (err %v)", task.Status, err)
			}
		})
	}
	for _, row := range phiguardtest.Allowed() {
		t.Run("allowed/"+row.Name, func(t *testing.T) {
			task, err := run(t, "review "+row.Text, "finding: "+row.Text)
			if err != nil || task.Status != "completed" {
				t.Fatalf("status %q err %v", task.Status, err)
			}
		})
	}
}

// runTaskScreened creates and runs a one-step task whose model always replies reply, and fails t when
// the model got, or the store kept, text that holds patient data.
func runTaskScreened(t *testing.T, ctx context.Context, store *Store, db *sql.DB, goal, reply string) (LongTermTask, error) {
	t.Helper()
	stored := func(t *testing.T, taskID string) []string {
		t.Helper()
		var out []string
		for _, q := range []string{
			`SELECT title || char(9) || goal || char(9) || working_memory || char(9) || final_output || char(9) || error || char(9) || status FROM gv_tasks WHERE id = ?`,
			`SELECT title || char(9) || query || char(9) || output || char(9) || error || char(9) || status FROM gv_task_steps WHERE task_id = ?`,
			`SELECT label || char(9) || content || char(9) || summary FROM gv_nodes WHERE id LIKE 'task_memory:' || ? || ':%'`,
		} {
			rows, err := db.QueryContext(ctx, q, taskID)
			if err != nil {
				t.Fatal(err)
			}
			for rows.Next() {
				var s string
				if err := rows.Scan(&s); err != nil {
					t.Fatal(err)
				}
				out = append(out, s)
			}
			_ = rows.Close()
		}
		return out
	}
	var sent []string
	llm := func(_ context.Context, sys, usr string, _, _ int) (string, error) {
		sent = append(sent, sys, usr)
		return reply, nil
	}
	task, err := store.CreateLongTermTask(ctx, CreateTaskInput{Title: "ledger review", Goal: goal,
		Steps: []TaskStepInput{{Title: "inspect", Query: "ledger"}}}, llm, nil)
	if err != nil {
		return task, err
	}
	task, err = store.RunLongTermTask(ctx, task.ID, llm, nil)
	for _, s := range sent {
		if holdsPatientData(s) {
			t.Errorf("model got %q", s)
		}
	}
	for _, s := range stored(t, task.ID) {
		if holdsPatientData(s) {
			t.Errorf("stored %q", s)
		}
	}
	return task, err
}

// Class C (D3h): a legacy session whose folder (the source) is named after patient data is never copied
// into train.jsonl; the pair is counted in patient_data. Must-pass: an allowed folder name is exported.
func TestExportScreensLegacySource(t *testing.T) {
	base := safeTempDir(t)
	ts := "2026-12-07T09:00:00Z"
	n := 0
	export := func(t *testing.T, source string) (ExportResult, string, bool) {
		t.Helper()
		n++
		store := NewStore(filepath.Join(base, fmt.Sprintf("case%d", n)))
		defer func() { _ = store.Close() }()
		// A source is one folder: rows with a slash are path forms, covered by the graph folder test.
		dir := filepath.Join(store.SessionsDir(), source)
		if strings.ContainsAny(source, "/\x00") || source == "" || source == "." || source == ".." || os.MkdirAll(dir, 0o700) != nil {
			return ExportResult{}, "", false
		}
		var legacy []byte
		for _, m := range []ParsedMessage{
			{Role: "user", Text: "หัก ณ ที่จ่าย 3% สำหรับค่าบริการทำความสะอาด คิดจากฐานก่อน VAT หรือฐานรวม VAT แล้ว ช่วยอธิบายเป็นสตางค์", TS: &ts},
			{Role: "assistant", Text: "คิดจากฐานก่อน VAT เช่น ค่าบริการ 10,000 บาท หัก 3% = 30000 สตางค์", TS: &ts},
		} {
			line, _ := json.Marshal(Record{Source: source, Session: "billing-1", Role: m.Role, Text: m.Text, TS: m.TS})
			legacy = append(append(legacy, line...), '\n')
		}
		if err := os.WriteFile(filepath.Join(dir, "billing-1.jsonl"), legacy, 0o600); err != nil {
			return ExportResult{}, "", false
		}
		res, err := store.Export()
		if err != nil {
			t.Fatalf("Export: %v", err)
		}
		train, _ := os.ReadFile(res.TrainFile)
		return res, string(train), true
	}
	for _, row := range phiguardtest.Blocked() {
		res, train, ok := export(t, row.Text)
		if ok && (holdsPatientData(train) || res.PatientData != 1) {
			t.Errorf("legacy source %q (%s) exported (patient_data=%d): %s", row.Text, row.Name, res.PatientData, train)
		}
	}
	for _, row := range phiguardtest.AllowedInJSON() {
		if res, train, ok := export(t, row.Text); ok && (res.Asked != 1 || !strings.Contains(train, "หัก ณ ที่จ่าย")) {
			t.Errorf("allowed source %q (%s) lost (asked=%d)", row.Text, row.Name, res.Asked)
		}
	}
}

// Class C (D3h): excluding a folder named after patient data always works (it protects the folder) but
// exclude.txt never holds the name; the folder and everything below it stay excluded and can be removed
// again. Must-pass: an allowed folder is stored as written.
func TestExcludeNeverStoresPatientPath(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	for _, row := range phiguardtest.Blocked() {
		folder := "/Users/x/" + row.Text
		if _, err := store.Exclude(folder, false); err != nil {
			t.Errorf("exclude %q (%s): %v", folder, row.Name, err)
			continue
		}
		raw, _ := os.ReadFile(store.ExcludeFile())
		if holdsPatientData(string(raw)) {
			t.Errorf("exclude.txt holds %q (%s)", raw, row.Name)
		}
		if !IsExcluded(filepath.Join(folder, "sub"), store.Excluded()) {
			t.Errorf("%q (%s) not excluded", folder, row.Name)
		}
		if _, err := store.Exclude(folder, true); err != nil || len(store.Excluded()) != 0 {
			t.Errorf("remove %q (%s): %v, left %v", folder, row.Name, err, store.Excluded())
		}
	}
	for _, row := range phiguardtest.Allowed() {
		folder := filepath.Clean("/Users/x/" + row.Text)
		if strings.ContainsAny(folder, "\r\n") {
			continue
		}
		if _, err := store.Exclude(folder, false); err != nil || !slices.Contains(store.Excluded(), folder) {
			t.Errorf("allowed %q (%s): %v, stored %v", folder, row.Name, err, store.Excluded())
		}
		_, _ = store.Exclude(folder, true)
	}
}

// Class C (D3h): a knowledge upload whose text, file name or folder holds patient data is refused with
// ErrBlocked and nothing is kept on disk or in the manifest. Must-pass: allowed text is stored as sent.
func TestKnowledgeUploadIsScreened(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	stored := func() string {
		var all strings.Builder
		_ = filepath.WalkDir(store.KnowledgeDir(), func(p string, d os.DirEntry, err error) error {
			if err == nil {
				rel, _ := filepath.Rel(store.KnowledgeDir(), p)
				all.WriteString(rel + "\n")
				if !d.IsDir() {
					raw, _ := os.ReadFile(p)
					all.Write(raw)
				}
			}
			return nil
		})
		return all.String()
	}
	n := 0
	for _, row := range phiguardtest.Blocked() {
		for _, up := range []struct{ folder, name, body string }{
			{"", "note.txt", "Patient summary\n" + row.Text},
			{row.Text, "note.txt", "ยอดขายเดือนนี้"},
			{"", row.Text + ".txt", "ยอดขายเดือนนี้"},
		} {
			// A unique body per upload, since an identical body is a duplicate that writes nothing.
			n++
			body := up.body + strings.Repeat(" ", n)
			_, _, _, err := store.SaveKnowledgeUploadFor("org1", "u1", up.folder, up.name, "", strings.NewReader(body))
			// A name is cleaned (base name, safe characters) before the screen, so only a patient body must be refused;
			// the directory check below proves no name stored patient data.
			if err == nil && up.folder == "" && up.name == "note.txt" {
				t.Errorf("upload %q/%q stored (%s)", up.folder, up.name, row.Name)
			}
			if all := stored(); holdsPatientData(all) {
				t.Fatalf("knowledge dir holds %q after %s", all, row.Name)
			}
		}
	}
	for _, row := range phiguardtest.Allowed() {
		if e, _, _, err := store.SaveKnowledgeUploadFor("org1", "u1", "", "note.txt", "", strings.NewReader("ยอดขาย "+row.Text)); err != nil {
			t.Errorf("allowed %q (%s): %v", row.Text, row.Name, err)
		} else if raw, _ := os.ReadFile(e.Path); string(raw) != "ยอดขาย "+row.Text {
			t.Errorf("allowed %q stored as %q", row.Text, raw)
		}
	}
}

// Class B/C (D3h): a fine-tune run whose training log or error holds patient data is stored with the generic
// gate message instead, and a private folder named with patient data is never created. Must-pass: an allowed
// log is stored as written.
func TestFineTuneRunAndPrivateDirsAreScreened(t *testing.T) {
	ctx := context.Background()
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	readRun := func(id string) (logText, errText string) {
		if err := db.QueryRowContext(ctx, `SELECT log_text, error FROM gv_finetune_runs WHERE id=?`, id).Scan(&logText, &errText); err != nil {
			t.Fatalf("run %s not stored: %v", id, err)
		}
		return logText, errText
	}
	for i, row := range phiguardtest.Blocked() {
		id := fmt.Sprintf("run-b%c", 'a'+i%26) + strings.Repeat("x", i/26)
		saveFineTuneRun(ctx, db, FineTuneRun{ID: id, RoleID: "r", Method: "mlx_lora", Status: "failed", LogText: "step 1\n" + row.Text, Error: "mlx_lm lora failed"})
		if logText, errText := readRun(id); holdsPatientData(logText+"\n"+errText) || errText != phiguard.ErrBlocked.Error() {
			t.Errorf("run log %q error %q (%s)", logText, errText, row.Name)
		}
		if _, err := store.ensurePrivateDir("roles", row.Text); err == nil {
			t.Errorf("private dir %q created (%s)", row.Text, row.Name)
		}
	}
	for i, row := range phiguardtest.Allowed() {
		id := fmt.Sprintf("run-a%c", 'a'+i%26) + strings.Repeat("x", i/26)
		saveFineTuneRun(ctx, db, FineTuneRun{ID: id, RoleID: "r", Method: "mlx_lora", Status: "completed", LogText: row.Text})
		if logText, _ := readRun(id); logText != row.Text {
			t.Errorf("allowed log %q stored as %q (%s)", row.Text, logText, row.Name)
		}
	}
	var all strings.Builder
	_ = filepath.WalkDir(store.Root, func(p string, _ os.DirEntry, _ error) error {
		rel, _ := filepath.Rel(store.Root, p)
		all.WriteString(rel + "\n")
		return nil
	})
	if holdsPatientData(all.String()) {
		t.Errorf("store holds a patient folder name: %q", all.String())
	}
}

// Class D (D3h): a scanned page goes to the OCR engine only after its file name passes the gate. The page
// image is not text; what OCR reads back is screened where it is kept. Must-pass: corpus names still reach OCR.
func TestOCRPageSendIsScreened(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 200, 120))
	for i := range img.Pix {
		img.Pix[i] = 250
		if (i/200)%6 == 0 {
			img.Pix[i] = 20
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	send := func(name string) (calls int) {
		ocr := func(context.Context, string, int, []byte) (PageOCRResult, error) {
			calls++
			return PageOCRResult{}, errors.New("stub")
		}
		_, _ = ocrImagePages(context.Background(), name+".png", [][]byte{buf.Bytes()}, "ภาพ", ocr)
		return calls
	}
	for _, row := range phiguardtest.Blocked() {
		if n := send(row.Text); n != 0 {
			t.Errorf("%s: OCR received a page named with patient data (%d calls)", row.Name, n)
		}
	}
	for _, row := range phiguardtest.Allowed() {
		if n := send(row.Text); n != 1 {
			t.Errorf("%s: allowed page reached OCR %d times, want 1", row.Name, n)
		}
	}
}

// Class D (D3h): the legacy HDG node upgrade writes titles and categories read back from stored files
// through the gate, so a legacy file holding patient data never becomes a node label or summary.
func TestLegacyNodeUpgradeIsScreened(t *testing.T) {
	leg := NewStore(safeTempDir(t))
	defer func() { _ = leg.Close() }()
	ldb, err := leg.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for i, row := range phiguardtest.Blocked() {
		code := fmt.Sprintf("FIN-%c%c", 'A'+i/26, 'A'+i%26)
		md := "# HDG-" + code + " " + row.Text + "\n\n- หมวด: " + row.Text + "\n- หน่วยงาน: ฝ่ายการเงิน\n- แท็ก: HDG-" + code + "\n\nอนุมัติโดยผู้อำนวยการฝ่าย"
		if _, err := ldb.Exec(`INSERT INTO gv_nodes(id, kind, label, path, summary, content, updated_at) VALUES(?, 'file', ?, '', '', ?, ?)`,
			"file:"+code, "HDG-"+code+".md", md, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := leg.RecoverInterruptedJobs(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := ldb.Query(`SELECT id, label, summary FROM gv_nodes`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id, label, summary string
		if err := rows.Scan(&id, &label, &summary); err != nil {
			t.Fatal(err)
		}
		if holdsPatientData(label) || holdsPatientData(summary) {
			t.Errorf("%s: legacy upgrade stored patient data in label %q / summary %q", id, label, summary)
		}
	}
}

// Class D (D3h): connecting Claude desktop copies its config to a .bak only through the gate, so a config
// that holds patient data is never copied. Must-pass: a corpus-safe config is still backed up.
func TestMCPConfigBackupIsScreened(t *testing.T) {
	home := safeTempDir(t)
	t.Setenv("HOME", home)
	store := NewStore(filepath.Join(home, "store"))
	cfg := claudeDesktopConfigPath()
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	backup := func(text string) bool {
		_ = os.Remove(cfg + ".bak")
		raw, _ := json.Marshal(map[string]any{"preferences": map[string]string{"note": text}})
		if err := os.WriteFile(cfg, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		store.InstallMCP([]string{"desktop"}, "/tmp/obserp-cli")
		_, err := os.Stat(cfg + ".bak")
		return err == nil
	}
	for _, row := range phiguardtest.Blocked() {
		if backup(row.Text) {
			t.Errorf("%s: config holding patient data was copied to .bak", row.Name)
		}
	}
	for _, row := range phiguardtest.AllowedInJSON() {
		if !backup(row.Text) {
			t.Errorf("%s: corpus-safe config was not backed up", row.Name)
		}
	}
}

// Class D (D3h): flattening a cached model links each file only after its name passes the gate, so a cache
// file named with patient data never appears in the store. Must-pass: corpus-safe names are linked.
func TestMLXSnapshotLinkNamesAreScreened(t *testing.T) {
	tmp := safeTempDir(t)
	store := NewStore(filepath.Join(tmp, "store"))
	snap := filepath.Join(tmp, "snap")
	if err := os.MkdirAll(snap, 0o700); err != nil {
		t.Fatal(err)
	}
	type file struct{ name, rowName string }
	var blocked, allowed []file
	for i, row := range phiguardtest.Blocked() {
		blocked = append(blocked, file{fmt.Sprintf("b%c%c-%s", 'a'+i/26, 'a'+i%26, CleanName(row.Text)), row.Name})
	}
	for i, row := range phiguardtest.Allowed() {
		allowed = append(allowed, file{fmt.Sprintf("a%c%c-%s", 'a'+i/26, 'a'+i%26, CleanName(row.Text)), row.Name})
	}
	link := func(f file) bool {
		if err := os.WriteFile(filepath.Join(snap, f.name), []byte("w"), 0o600); err != nil {
			t.Fatal(err)
		}
		defer func() { _ = os.Remove(filepath.Join(snap, f.name)) }()
		target, _ := store.LinkMLXSnapshot(LocalMLXModel{Repo: "mlx-community/test-model", Dir: snap})
		_, err := os.Stat(filepath.Join(target, f.name))
		return target != "" && err == nil
	}
	for _, f := range blocked {
		if !holdsPatientData(f.name) {
			continue // CleanName dropped the patient part
		}
		if link(f) {
			t.Errorf("%s: cache file named with patient data was linked into the store", f.rowName)
		}
	}
	for _, f := range allowed {
		if holdsPatientData(f.name) {
			continue // CleanName dropped the label that made the number safe
		}
		if !link(f) {
			t.Errorf("%s: corpus-safe cache file was not linked", f.rowName)
		}
	}
}
