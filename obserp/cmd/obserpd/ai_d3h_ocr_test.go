package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Boom-Vitt/obserp/internal/datafactory"
	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/phiguard/phiguardtest"
)

// TestOCRModelSendIsScreenedAsSent: an OCR model send is refused on the text the request carries, raw and
// as the JSON sourceText the extractor gets ("NATIONAL_ID\nTax ID ..." with a real break), and nothing is sent (D3h).
func TestOCRModelSendIsScreenedAsSent(t *testing.T) {
	send := func(text string) (sent bool, err error) {
		source, _ := json.Marshal(map[string]string{"sourceText": text})
		for _, msgs := range [][]map[string]any{
			{{"role": "system", "content": "อ่านใบเสร็จ"}, {"role": "user", "content": text, "images": []string{"AAAA"}}},
			{{"role": "system", "content": "extract"}, {"role": "user", "content": string(source)}},
		} {
			_, err = phiguard.Call(ocrSentTexts(msgs), func() (string, error) { sent = true; return "", nil })
			if err == nil {
				return sent, nil
			}
		}
		return sent, err
	}
	for _, row := range phiguardtest.Blocked() {
		if sent, err := send(row.Text); sent || err == nil {
			t.Errorf("sent to the OCR model: %s", row.Name)
		}
	}
	for _, row := range phiguardtest.AllowedInJSON() {
		if sent, err := send(row.Text); !sent || err != nil {
			t.Errorf("refused %s: %v", row.Name, err)
		}
	}
}

// TestLearnedScanNoteIsScreened: an image upload is screened when it is learned, on the text OCR read from
// it; a page that holds patient data never becomes a knowledge note, a clean one does (D3h).
func TestLearnedScanNoteIsScreened(t *testing.T) {
	t.Parallel()
	env := testEnv()
	kbNoModel(t, env)
	tmp := t.TempDir()
	rt, ts := startBoundTestDaemon(t, daemonConfig{Env: env, DataFactoryDir: filepath.Join(tmp, "store"), DataFactorySourceHome: filepath.Join(tmp, "home")})
	if err := rt.dataFactory.BindWorkspace(t.Context(), fixtureOrgID); err != nil {
		t.Fatal(err)
	}
	blocked, allowed := phiguardtest.Blocked()[0], phiguardtest.Allowed()[0]
	const lead = "แนวทางปฏิบัติเมื่อไฟฟ้าดับ แจ้งทีมวิศวกรรมอาคารภายใน 15 นาที\n"
	rt.dfJobMu.Lock()
	rt.knowledgeOCR = func(_ context.Context, filename string, _ int, _ []byte) (datafactory.PageOCRResult, error) {
		if strings.Contains(filename, "blocked") {
			return datafactory.PageOCRResult{Text: lead + blocked.Text}, nil
		}
		return datafactory.PageOCRResult{Text: lead + allowed.Text}, nil
	}
	rt.dfJobMu.Unlock()

	client := &http.Client{Timeout: 30 * time.Second}
	owner := loginFixtureDaemon(t, ts, client)
	files := map[string][]byte{
		"blocked-scan.pdf": makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 41)}),
		"allowed-scan.pdf": makeScannedPDFBytes(t, [][]byte{makeCrispScanImage(t, true, 42)}),
	}
	if code, up := knowledgeUploadBytes(t, client, ts, owner, "", files); code != http.StatusOK || up.Added != 2 {
		t.Fatalf("upload: code=%d %+v", code, up)
	}
	settled := waitKnowledgeSettled(t, client, ts, owner).Status.Files
	if len(settled) != 2 {
		t.Fatalf("want two rows, got %+v", settled)
	}
	for _, f := range settled {
		switch {
		case strings.Contains(f.Name, "blocked") && f.NoteID != "":
			t.Errorf("%s became a knowledge note: %+v", blocked.Name, f)
		case strings.Contains(f.Name, "allowed") && f.NoteID == "":
			t.Errorf("%s was not learned: %+v", allowed.Name, f)
		}
	}
}
