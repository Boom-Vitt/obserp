package datafactory

import (
	"bytes"
	"context"
	"errors"
	"testing"
)

func TestKnowledgeRevisionBindsBytesAndRole(t *testing.T) {
	s := NewStore(safeTempDir(t))
	defer s.Close()
	var reads int
	ctx := WithLocalPageReview(t.Context(), func(context.Context, string, int, []byte) (PageOCRResult, error) {
		reads++
		return PageOCRResult{Text: "Office desk"}, nil
	})
	upload := func(role string, raw []byte) LearnedFile {
		t.Helper()
		entry, _, _, err := s.SaveKnowledgeUploadForContext(ctx, "org", "admin", "", "inventory.jpg", role, bytes.NewReader(raw), nil)
		if err != nil {
			t.Fatal(err)
		}
		return entry
	}
	img := makeSyntheticScanJPEG(t, 25)
	first := upload("", img)
	restricted := upload("accountant", img)
	deny := func(e LearnedFile) {
		t.Helper()
		err := s.WithKnowledgeEntry(e, func(*LearnedFile) error { t.Fatal("stale writer entered"); return nil })
		if !errors.Is(err, ErrKnowledgeChanged) {
			t.Fatalf("stale revision: %v", err)
		}
	}
	deny(first)
	updated := upload("accountant", makeSyntheticScanJPEG(t, 240))
	deny(restricted)
	before := reads
	wrong := updated
	wrong.SHA256 = first.SHA256
	if _, err := ExtractKnowledgeEntry(ctx, wrong); !errors.Is(err, ErrKnowledgeUnreadable) || reads != before {
		t.Fatalf("different bytes reached the reader: %v", err)
	}
	if doc, err := ExtractKnowledgeEntry(ctx, updated); err != nil || doc.Body != "Office desk" || reads != before+1 {
		t.Fatalf("current bytes rejected: %v", err)
	}
}
