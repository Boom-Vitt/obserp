package datafactory

import (
	"context"
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// A claim form with no hospital number is held on every way a PDF or a picture enters the Data Factory. Synthetic.
func TestClaimFormPDFAndPictureAreHeld(t *testing.T) {
	const form = "Insured: Somchai Test\nDiagnosis: J18.9 Pneumonia"
	store := NewStore(safeTempDir(t))
	defer func() { _ = store.Close() }()
	if _, err := store.SaveKnowledgeFile("", "form.pdf", strings.NewReader(string(makeTextPDF(form)))); !errors.Is(err, phiguard.ErrBlocked) {
		t.Errorf("upload: %v", err)
	}
	if _, err := os.Stat(filepath.Join(store.KnowledgeDir(), "form.pdf")); !os.IsNotExist(err) {
		t.Errorf("the refused upload is on disk: %v", err)
	}
	if _, err := store.SaveKnowledgeFile("", "policy.pdf", strings.NewReader(string(makeTextPDF("Clinic hours 07:30 to 19:00")))); err != nil {
		t.Errorf("an ordinary PDF: %v", err)
	}

	// The same form as Word, Excel or plain text.
	lines := strings.Split(form, "\n")
	word := "<w:document xmlns:w=\"w\"><w:body><w:p><w:r><w:t>" + strings.Join(lines, "</w:t></w:r></w:p><w:p><w:r><w:t>") + "</w:t></w:r></w:p></w:body></w:document>"
	shared := "<sst><si><t>" + strings.Join(lines, "</t></si><si><t>") + "</t></si></sst>"
	sheet := `<worksheet><sheetData><row r="1"><c r="A1" t="s"><v>0</v></c></row><row r="2"><c r="A2" t="s"><v>1</v></c></row></sheetData></worksheet>`
	for name, data := range map[string]string{
		"form.docx": string(makeSyntheticDOCX(t, word)), "form.xlsx": string(makeSyntheticXLSX(t, shared, sheet)), "form.txt": form, "form.csv": "ผู้เอาประกัน,การวินิจฉัย\nสมชาย ทดสอบ,ปอดอักเสบ", "form.md": form,
	} {
		if _, err := store.SaveKnowledgeFile("", name, strings.NewReader(data)); !errors.Is(err, phiguard.ErrBlocked) {
			t.Errorf("%s: %v", name, err)
		}
		if _, err := os.Stat(filepath.Join(store.KnowledgeDir(), name)); !os.IsNotExist(err) {
			t.Errorf("the refused %s is on disk: %v", name, err)
		}
	}

	// One already in the folder is not learned.
	path := filepath.Join(safeTempDir(t), "form.pdf")
	if err := os.WriteFile(path, makeTextPDF(form), 0o600); err != nil {
		t.Fatal(err)
	}
	if doc, err := ExtractKnowledgeDocument(t.Context(), path, nil); err != nil || !doc.Flagged || doc.Body != "" {
		t.Errorf("learned: %+v %v", doc, err)
	}

	// A scanned one was read to find that out, so the reason must not say it was not read.
	scanned, err := ocrImagePages(t.Context(), "form.jpg", [][]byte{makeSyntheticScanJPEG(t, 20)}, "ภาพ", func(context.Context, string, int, []byte) (PageOCRResult, error) {
		return PageOCRResult{Text: form}, nil
	})
	if err != nil || !scanned.Flagged || scanned.Body != "" || !strings.Contains(scanned.ReasonTH, "มีข้อมูลผู้ป่วย") {
		t.Errorf("scanned page: %+v %v", scanned, err)
	}

	store.ReadMedia = func(context.Context, string, []byte) (string, bool) { return form, true }
	turn := []ParsedMessage{{Role: "user", Text: "ดูรูปนี้", Media: []PastedMedia{{MediaType: "image/png", Data: base64.StdEncoding.EncodeToString(d3ePNG(t))}}}}
	if _, _, err := store.saveLocked(t.Context(), "claude-code", "claim", turn); !IsHeldPatientData(err) || len(mediaFiles(t, store)) != 0 {
		t.Errorf("pasted picture: %v", err)
	}
}
