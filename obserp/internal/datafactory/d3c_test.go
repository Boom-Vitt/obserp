package datafactory

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// D3c (Codex review): the session ID and working folder are stored with every row, but only the text was screened.
func TestSessionAndFolderAreScreened(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	clean := []ParsedMessage{{Role: "user", Text: "สรุปยอดขายเดือนนี้"}, {Role: "assistant", Text: "ยอดขาย 1,200 บาท"}}
	if _, _, err := store.saveLocked(context.Background(), "claude-code", d3HN, clean); !IsHeldPatientData(err) {
		t.Fatalf("patient session ID: err = %v", err)
	}
	cwd := "/Users/x/ผู้ป่วย/" + d3HN
	inFolder := []ParsedMessage{{Role: "user", Text: "สรุปยอดขายเดือนนี้", CWD: &cwd}}
	if _, _, err := store.saveLocked(context.Background(), "claude-code", "s1", inFolder); !IsHeldPatientData(err) {
		t.Fatalf("patient working folder: err = %v", err)
	}
	if files, _ := filepath.Glob(filepath.Join(store.SessionsDir(), "*", "*")); len(files) != 0 {
		t.Fatalf("held sessions left files: %v", files)
	}
}

// D3c: blank OCR text screens nothing, and OCR reads only an animation's first frame; neither may be stored.
func TestBlankOrAnimatedMediaIsNotStored(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	for name, c := range map[string]struct{ raw, text string }{
		"blank":    {"\x89PNG\r\n\x1a\nslip", " \n"},
		"apng":     {"\x89PNG\r\n\x1a\n\x00\x00\x00\x08acTL\x00\x00\x00\x02\x00\x00\x00\x00", "ใบเสร็จ 50 บาท"},
		"animwebp": {"RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x02\x00\x00\x00ANIM", "ใบเสร็จ 50 บาท"},
	} {
		store.ReadMedia = func(context.Context, string, []byte) (string, bool) { return c.text, true }
		turn := []ParsedMessage{{Role: "user", Text: "ดูสลิปนี้", Media: []PastedMedia{{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString([]byte(c.raw))}}}}
		if n, notSaved, err := store.saveLocked(context.Background(), "claude-code", name, turn); err != nil || n != 1 || notSaved != 1 || len(mediaFiles(t, store)) != 0 {
			t.Fatalf("%s: n=%d notSaved=%d err=%v files=%v", name, n, notSaved, err, mediaFiles(t, store))
		}
	}
}

// D3c: a folder named after a patient became the index file name; only paths below it were screened.
func TestOCRIndexRefusesPatientFolderAndOutsideImages(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	base := safeTempDir(t)
	hnDir := filepath.Join(base, d3HN)
	ocrFolder(t, hnDir)
	if res, err := store.AddOCR(hnDir); err == nil {
		t.Fatalf("patient folder indexed as %s", res.OutputFile)
	}
	if files, _ := filepath.Glob(filepath.Join(store.OCRDir(), "*")); len(files) != 0 {
		t.Fatalf("patient folder left an index: %v", files)
	}

	// An image beside the folder stays allowed; its path below the shared parent is screened (not reproduced as a leak).
	outside := filepath.Join(base, "HN 651188", "b.png")
	if err := os.MkdirAll(filepath.Dir(outside), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(outside, []byte("png"), 0o600); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(base, "slips")
	ocrFolder(t, dir)
	writeJSONL(t, filepath.Join(dir, "manifest.jsonl"), []any{
		map[string]any{"image": "a.png", "text": "ใบเสร็จ 50 บาท"},
		map[string]any{"image": outside, "text": "ใบเสร็จ 70 บาท"},
	})
	res, err := store.AddOCR(dir)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := os.ReadFile(res.OutputFile)
	if res.Total != 1 || res.PatientData != 1 || strings.Contains(string(out), "651188") {
		t.Fatalf("outside patient image indexed (total=%d patient=%d):\n%s", res.Total, res.PatientData, out)
	}
}

// D3c: a folder excluded while the scan ran was still written to the index.
func TestOCRIndexHonoursExclusionAddedMidScan(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	dir := filepath.Join(safeTempDir(t), "slips")
	ocrFolder(t, dir)
	unlock, err := store.lockStore()
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := store.AddOCR(dir); done <- err }()
	time.Sleep(300 * time.Millisecond) // the scan has read the exclusions and is waiting for the store lock
	if err := os.WriteFile(store.ExcludeFile(), []byte(dir+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := <-done; err == nil {
		t.Fatal("index written after its folder was excluded")
	}
	if files, _ := filepath.Glob(filepath.Join(store.OCRDir(), "*")); len(files) != 0 {
		t.Fatalf("excluded folder left an index: %v", files)
	}
}

// D3c: a patient-named folder reached the advisor model, the research queries and the saved report.
func TestAdvisorEvidenceLeavesOutPatientFolders(t *testing.T) {
	d3RequireGated(t, d3HN)
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	home := safeTempDir(t)
	hnDir := filepath.Join(home, d3HN)
	ocrFolder(t, hnDir)
	ocrFolder(t, filepath.Join(home, "slips", d3HN))
	ev, err := store.ScanDiskEvidence(context.Background(), AdvisorOptions{HomeDir: home, Roots: []string{home, hnDir}, MaxDepth: 4, MaxFiles: 100})
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(ev)
	if strings.Contains(string(raw), "651187") {
		t.Fatalf("advisor evidence holds a patient folder:\n%s", raw)
	}
	if len(ev.Disk.TopFolders) == 0 && ev.Disk.FilesScanned == 0 {
		t.Fatalf("fixture scanned nothing: %s", raw)
	}
}

// D3c: two adds of one name both passed the exists check, and the second overwrote the first.
func TestConcurrentRoleAddsNeverOverwrite(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	var wg sync.WaitGroup
	var mu sync.Mutex
	won := []string{}
	start := make(chan struct{})
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			prompt := fmt.Sprintf("ตอบเรื่องบัญชี แบบที่ %d", i)
			if _, err := store.UpsertBotRole(ctx, CreateRoleInput{Name: "ผู้ช่วยขาย", SystemPrompt: prompt}); err == nil {
				mu.Lock()
				won = append(won, prompt)
				mu.Unlock()
			}
		}(i)
	}
	close(start)
	wg.Wait()
	roles, _ := store.ListBotRoles(ctx)
	stored := ""
	for _, r := range roles {
		if r.Name == "ผู้ช่วยขาย" {
			stored = r.SystemPrompt
		}
	}
	if len(won) != 1 || stored != won[0] {
		t.Fatalf("%d adds succeeded %v; stored %q", len(won), won, stored)
	}
}

// A role written before the gate existed is read back as it was stored; chat screens it (D3c).
func TestLegacyPatientRoleIsHeld(t *testing.T) {
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	ctx := context.Background()
	role, err := store.UpsertBotRole(ctx, CreateRoleInput{Name: "ผู้ช่วยเก่า", SystemPrompt: "ตอบเรื่องบัญชี"})
	if err != nil || role.HoldsPatientData() {
		t.Fatalf("clean role: %v held=%v", err, role.HoldsPatientData())
	}
	db, err := store.openGraphDB()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, "UPDATE gv_bot_roles SET system_prompt=? WHERE id=?", "ผู้ป่วย นายสมชาย ใจดี HN 65-12345", role.ID); err != nil {
		t.Fatal(err)
	}
	legacy, ok, err := store.GetBotRole(ctx, role.ID)
	if err != nil || !ok || !legacy.HoldsPatientData() {
		t.Fatalf("legacy patient role not held: ok=%v err=%v", ok, err)
	}
}

// Digits in two temp folders read as one national ID and dropped a clean folder at random (D3c). Since the
// owner's exact-bytes decision (D3g) the whole path is read too, so such a folder is held, a known false
// alarm; tests take safeTempDir.
func TestPathScreenKeepsFoldersApart(t *testing.T) {
	if !pathHoldsPatientData("/var/folders/2j/T/TestX1341766125/005/ocr-rel-subdir") || pathHoldsPatientData("/var/folders/2j/T/TestX1341766125/ocr-rel-subdir/005") {
		t.Fatal("the whole path, digits in two folders included, is not what was read")
	}
	for _, p := range []string{"/Users/x/HN 651187/scans", "/Users/x/ผู้ป่วย/HN 651187"} {
		if !pathHoldsPatientData(p) {
			t.Fatalf("%s passed the screen", p)
		}
	}
}
