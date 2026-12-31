package datafactory

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func TestPastedReviewRejectsBeforeReader(t *testing.T) {
	for name, raw := range map[string][]byte{
		"non-image":      []byte("%PDF-1.4"),
		"truncated":      d3ePNG(t)[:22],
		"two-frames":     d3eGIF(t, 2),
		"second-picture": append(d3ePNG(t), d3ePNG(t)...),
	} {
		t.Run(name, func(t *testing.T) {
			s := NewStore(safeTempDir(t))
			defer s.Close()
			calls := 0
			s.ReadMedia = func(context.Context, string, []byte) (string, bool) { calls++; return "receipt", true }
			n, skipped, err := s.saveLocked(t.Context(), "codex", "imported", d3eTurn(raw))
			if err != nil || n != 1 || skipped != 1 || calls != 0 || len(mediaFiles(t, s)) != 0 {
				t.Fatalf("rows=%d skipped=%d reads=%d files=%d err=%v", n, skipped, calls, len(mediaFiles(t, s)), err)
			}
		})
	}
}

func TestPastedReviewNoLateSave(t *testing.T) {
	s := NewStore(safeTempDir(t))
	defer s.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.ReadMedia = func(context.Context, string, []byte) (string, bool) { cancel(); return "receipt", true }
	n, skipped, err := s.saveLocked(ctx, "codex", "late-image", d3eTurn(d3ePNG(t)))
	if err != nil || n != 1 || skipped != 1 || len(mediaFiles(t, s)) != 0 {
		t.Fatalf("rows=%d skipped=%d files=%d err=%v", n, skipped, len(mediaFiles(t, s)), err)
	}
}

func TestPastedReviewHoldsWholeTurn(t *testing.T) {
	s := NewStore(safeTempDir(t))
	defer s.Close()
	calls := 0
	s.ReadMedia = func(context.Context, string, []byte) (string, bool) {
		calls++
		if calls == 1 {
			return "receipt", true
		}
		return d3HN, false
	}
	turn := append(d3eTurn(d3ePNG(t)), d3eTurn(d3eImage(t, true, 120))...)
	n, err := s.Save("codex", "held", turn)
	if !IsHeldPatientData(err) || n != 0 || calls != 2 || len(mediaFiles(t, s)) != 0 {
		t.Fatalf("rows=%d reads=%d files=%d err=%v", n, calls, len(mediaFiles(t, s)), err)
	}
	if _, e := os.Stat(filepath.Join(s.SessionsDir(), "codex", "held.jsonl")); !os.IsNotExist(e) {
		t.Fatalf("held conversation on disk: %v", e)
	}
}

func TestPastedReviewReimport(t *testing.T) {
	s := NewStore(safeTempDir(t))
	defer s.Close()
	photo := d3eImage(t, true, 222)
	comment := []byte("camera-location")
	raw := append([]byte{0xff, 0xd8, 0xff, 0xfe, 0, byte(len(comment) + 2)}, comment...)
	raw = append(raw, photo[2:]...)
	src := map[string]any{"type": "base64", "media_type": "image/heic", "data": base64.StdEncoding.EncodeToString(raw)}
	msg := map[string]any{"sender": "human", "text": "check receipt", "content": []any{map[string]any{"type": "image", "source": src}}}
	input, err := json.Marshal([]any{map[string]any{"uuid": "repeat", "chat_messages": []any{msg}}})
	if err != nil {
		t.Fatal(err)
	}
	var reviewed []byte
	calls := 0
	s.ReadMedia = func(ctx context.Context, mime string, clean []byte) (string, bool) {
		calls++
		if PageMedicalHold(ctx) || !phiguard.Gated(ctx) || mime != "image/jpeg" || bytes.Contains(clean, []byte("camera-location")) || bytes.Equal(clean, raw) {
			t.Errorf("raw bytes or incorrect MIME sent to reader: %s", mime)
		}
		reviewed = bytes.Clone(clean)
		return "order A", true
	}
	for i := 1; i <= 2; i++ {
		got, err := s.ImportBytes("sample.json", input)
		if err != nil || got.Imported != 1 || got.MediaNotSaved != 0 || calls != i {
			t.Fatalf("import %d, calls=%d kept=%d skipped=%d err=%v", i, calls, got.Imported, got.MediaNotSaved, err)
		}
		rows, err := s.ReadSession(t.Context(), "claude-chat", "repeat", 5)
		if err != nil || len(rows) != 1 || len(rows[0].Media) != 1 || len(mediaFiles(t, s)) != 1 {
			t.Fatalf("missing or extra attachment on re-read: %v", err)
		}
		stored, err := os.ReadFile(filepath.Join(s.MediaDir(), rows[0].Media[0]))
		if err != nil || !bytes.Equal(stored, reviewed) {
			t.Fatalf("saved bytes differ from reviewed ones: %v", err)
		}
	}
}

func TestPastedReviewKeepsEitherHold(t *testing.T) {
	// Paired stripes can lose contrast or colour when the reader sees a 2:1 reduction.
	for _, sourceHeld := range []bool{true, false} {
		img := image.NewRGBA(image.Rect(0, 0, 3600, 256))
		for y := range img.Bounds().Dy() {
			for x := range img.Bounds().Dx() {
				v := uint8(60 + 132*(x/2)/1800)
				c := color.RGBA{v + 36, v - 36, v, 255}
				if sourceHeld {
					if x%2 != 0 {
						v = 252 - v
					}
					c = color.RGBA{v, v, v, 255}
				} else if x%2 != 0 {
					c.R, c.G = c.G, c.R
				}
				img.SetRGBA(x, y, c)
			}
		}
		var raw bytes.Buffer
		if err := png.Encode(&raw, img); err != nil {
			t.Fatal(err)
		}
		if phiguard.LooksMedicalImage(img) != sourceHeld {
			t.Fatalf("bad source fixture: want held=%t", sourceHeld)
		}
		s := NewStore(safeTempDir(t))
		defer s.Close()
		calls := 0
		s.ReadMedia = func(ctx context.Context, mime string, clean []byte) (string, bool) {
			calls++
			if !PageMedicalHold(ctx) || PageSourceAllows(ctx, "document") == sourceHeld || !phiguard.Gated(ctx) || mime != "image/png" || phiguard.LooksMedicalScan(clean) == sourceHeld {
				t.Fatalf("missing evidence in reader: sourceHeld=%t", sourceHeld)
			}
			return "ordinary receipt", true
		}
		n, skipped, err := s.saveLocked(t.Context(), "codex", "chart", d3eTurn(raw.Bytes()))
		if err != nil || n != 1 || skipped != 1 || calls != 1 || len(mediaFiles(t, s)) != 0 {
			t.Fatalf("sourceHeld=%t rows=%d skipped=%d reads=%d files=%d err=%v", sourceHeld, n, skipped, calls, len(mediaFiles(t, s)), err)
		}
	}
}

func TestPastedReviewRechecksStoredCopy(t *testing.T) {
	s := NewStore(safeTempDir(t))
	defer s.Close()
	s.ReadMedia = func(context.Context, string, []byte) (string, bool) { return "receipt", true }
	turn := d3eTurn(d3ePNG(t))
	if _, err := s.Save("codex", "first", turn); err != nil {
		t.Fatal(err)
	}
	files := mediaFiles(t, s)
	if len(files) != 1 {
		t.Fatalf("missing stored image: %d", len(files))
	}
	if err := os.WriteFile(files[0], []byte("different"), 0600); err != nil {
		t.Fatal(err)
	}
	n, skip, err := s.saveLocked(t.Context(), "codex", "second", turn)
	if err != nil || n != 1 || skip != 1 {
		t.Fatalf("rows=%d skipped=%d err=%v", n, skip, err)
	}
	rows, err := s.ReadSession(t.Context(), "codex", "second", 1)
	if err != nil || len(rows) != 1 || len(rows[0].Media) != 0 {
		t.Fatalf("unexpected reference to different bytes: %v", err)
	}
}
