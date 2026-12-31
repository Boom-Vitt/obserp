package filescan

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

func deskPhoto(t *testing.T, box, noise bool) []byte {
	t.Helper()
	const width, height = 960, 720
	img := image.NewGray(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			v := 155 + 90*x/width
			if box && x > width/4 && x < 3*width/4 && y > height/3 && y < 2*height/3 {
				v = 70 + 45*y/height
			}
			if noise {
				v += (31*x+37*y+x*y)%7 - 3
			}
			img.Pix[y*img.Stride+x] = uint8(v)
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestLocalReviewKeepsPixelHold(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name string
		raw  []byte
		hold bool
	}{
		{"paper.jpg", deskPhoto(t, false, false), false},
		{"box.jpg", deskPhoto(t, true, false), false},
		{"noisy-paper.jpg", deskPhoto(t, false, true), true},
		{"noisy-box.jpg", deskPhoto(t, true, true), true},
		{"film.png", makeMedicalScanPNG(t), true},
		{"camera.HEIC", cameraJPEG(t), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, prepare := range []bool{false, true} {
				opts := Options{Filename: tc.name, CheckMedicalScan: true, PrepareImage: prepare}
				usual, err := ScanAndSanitize(t.Context(), tc.raw, opts)
				if tc.hold {
					if usual != nil || !errors.Is(err, ErrBlockedMedicalScan) {
						t.Fatalf("ordinary scan must reject held pixels, got %v", err)
					}
				} else if err != nil || usual.MedicalHold {
					t.Fatalf("unexpected ordinary hold: %v", err)
				}
				opts.LocalReview = true
				review, err := ScanAndSanitize(t.Context(), tc.raw, opts)
				if err != nil {
					t.Fatal(err)
				}
				if !review.Sanitized || review.MedicalHold != tc.hold || len(review.CleanBytes) == 0 || bytes.Contains(review.CleanBytes, []byte("fixture-metadata")) {
					t.Fatalf("unexpected local review, prepare=%t hold=%t", prepare, review.MedicalHold)
				}
				if usual != nil && !bytes.Equal(usual.CleanBytes, review.CleanBytes) {
					t.Error("review changed the verified image")
				}
				before, after := phiguard.LooksMedicalScan(tc.raw), phiguard.LooksMedicalScan(review.CleanBytes)
				if review.MedicalHold != (before || after) {
					t.Fatal("lost a hold during rendering")
				}
			}
		})
	}
}

func TestShadedDocumentUsesSamePixelsForChatAndOCR(t *testing.T) {
	for _, offset := range []int{0, 42, 48} {
		checkShadedPaper(t, offset, nil)
	}
}

func checkShadedPaper(t *testing.T, offset int, heic func(*testing.T, []byte) []byte) {
	t.Helper()
	t.Setenv("PATH", t.TempDir())
	const w, h = 1536, 2048
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := 141 - offset + 95*y/h + 8*x/w + (x*173+y*941+x*y*7)%11 - 5
			if y > 180 && y < 1140 && y%110 < 33 && x > 140 && x < 800 && x%28 < 8 {
				v = 30
			}
			img.Pix[y*img.Stride+x] = byte(v)
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, img, &jpeg.Options{Quality: 91}); err != nil {
		t.Fatal(err)
	}
	opts := Options{Filename: "receipt.jpg", CheckMedicalScan: true, LocalReview: true}
	input := raw.Bytes()
	if heic != nil {
		input = heic(t, input)
		opts.Filename = "IMG_4852.HEIC"
	}
	scan := func() *Result {
		t.Helper()
		out, err := ScanAndSanitize(t.Context(), input, opts)
		if err != nil {
			t.Fatal(err)
		}
		if !out.MedicalHold || !out.SourceHold.held || !out.SourceHold.Allows("document") {
			t.Fatal("expected a shaded document under review")
		}
		return out
	}
	chat := scan()
	opts.PrepareImage = true
	ocr := scan()
	if !bytes.Equal(chat.CleanBytes, ocr.CleanBytes) {
		t.Fatal("chat and OCR presented different pixels for review")
	}
	frame, err := jpeg.Decode(bytes.NewReader(ocr.CleanBytes))
	if err != nil || !phiguard.OrdinaryPhotoSurface(frame, "document") {
		t.Fatalf("unusable prepared document, offset %d: %v", offset, err)
	}
	r, _, _, _ := frame.At(12, 12).RGBA()
	want := 141 - offset
	if offset > 0 {
		want += 40
	}
	// Both codecs introduce a few levels of noise on the shaded paper.
	if delta := int(r>>8) - want; delta < -7 || delta > 7 {
		t.Errorf("unexpected exposure after preparation: offset %d, pixel %d", offset, r>>8)
	}
}

func TestLocalReviewKeepsEitherRendering(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	// At 2:1 reduction adjacent stripes blend. One chart loses contrast,
	// the other loses chroma. Neither result cancels a hold on the other.
	for _, sourceHold := range []bool{true, false} {
		img := image.NewRGBA(image.Rect(0, 0, 2*ocrMaxEdge, 256))
		for y := range img.Bounds().Dy() {
			for x := range img.Bounds().Dx() {
				v := uint8(60 + 132*(x/2)/ocrMaxEdge)
				c := color.RGBA{v + 36, v - 36, v, 255}
				if sourceHold {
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
		opts := Options{Filename: "chart.png", CheckMedicalScan: true, LocalReview: true, PrepareImage: true}
		result, err := ScanAndSanitize(t.Context(), raw.Bytes(), opts)
		if err != nil {
			t.Fatal(err)
		}
		before, after := phiguard.LooksMedicalImage(img), phiguard.LooksMedicalScan(result.CleanBytes)
		if before != sourceHold || before == after || !result.MedicalHold {
			t.Fatalf("source=%t render=%t hold=%t", before, after, result.MedicalHold)
		}
		opts.LocalReview = false
		if r, err := ScanAndSanitize(t.Context(), raw.Bytes(), opts); r != nil || !errors.Is(err, ErrBlockedMedicalScan) {
			t.Fatal("ordinary scan must block both charts")
		}
	}
}

func TestLocalReviewRejectsUnsafeInput(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	clean := cameraJPEG(t)
	if r, err := ScanAndSanitize(t.Context(), clean, Options{Filename: "image.jpg", LocalReview: true}); err == nil || r != nil {
		t.Fatal("local review without medical screening")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if r, err := ScanAndSanitize(ctx, clean, Options{Filename: "image.jpg", CheckMedicalScan: true, LocalReview: true}); r != nil || !errors.Is(err, context.Canceled) {
		t.Fatal("returned cancelled image")
	}
	for _, tc := range []struct {
		name string
		raw  []byte
		want error
	}{
		{"HN-651187.jpg", clean, ErrBlockedMedicalScan},
		{"empty.jpg", nil, ErrUnsupportedType},
		{"short.jpg", clean[:16], ErrUnsupportedImage},
		{"large.png", makeOversizedPNGHeader(70000, 2), ErrBlockedImageBomb},
		{"blocked.jpg", makeCleanJPEG(t, 64, 64, eicarString), ErrBlockedMalwareSignature},
		{"attachment.pdf", makeMinimalPDF("/EmbeddedFile"), ErrBlockedPDFActiveContent},
		{"attachment.docx", makeCleanDOCX(t, map[string][]byte{"word/media/image1.jpg": clean}), ErrOfficeMedia},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := ScanAndSanitize(t.Context(), tc.raw, Options{Filename: tc.name, CheckMedicalScan: true, LocalReview: true})
			if result != nil || !errors.Is(err, tc.want) {
				t.Fatalf("expected rejection %v, got %v", tc.want, err)
			}
		})
	}
	for name, raw := range map[string][]byte{"report.pdf": makeMinimalPDF(""), "letter.docx": makeCleanDOCX(t, nil)} {
		r, err := ScanAndSanitize(t.Context(), raw, Options{Filename: name, CheckMedicalScan: true, LocalReview: true})
		if err != nil || r.MedicalHold || r.Sanitized || !bytes.Equal(raw, r.CleanBytes) {
			t.Fatalf("ordinary document %s: %v", name, err)
		}
	}
}

func TestLocalReviewAntivirus(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX test scanner")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	opts := Options{Filename: "image.jpg", CheckMedicalScan: true, LocalReview: true}
	raw := deskPhoto(t, true, true)
	for _, tc := range []struct {
		label, first, second string
		reject               bool
	}{
		{"both clean", "0", "0", false},
		{"source refused", "1", "0", true},
		{"render refused", "0", "1", true},
		{"scanner failed", "2", "2", true},
	} {
		t.Run(tc.label, func(t *testing.T) {
			trace := filepath.Join(t.TempDir(), "trace")
			t.Setenv("TRACE", trace)
			script := `#!/bin/sh
echo fixture-only-output
if [ -e "$TRACE" ]; then
  /bin/cat > "$TRACE.render"
  exit ` + tc.second + `
fi
/bin/cat > "$TRACE"
exit ` + tc.first + "\n"
			if err := os.WriteFile(filepath.Join(dir, "clamscan"), []byte(script), 0700); err != nil {
				t.Fatal(err)
			}
			out, err := ScanAndSanitize(t.Context(), raw, opts)
			if tc.reject {
				if err == nil || out != nil {
					t.Fatal("failed scan returned a candidate")
				}
				want := ErrBlockedMalwareSignature
				if tc.first == "2" {
					want = ErrAntivirusUnavailable
				}
				if err != want {
					t.Fatalf("expected generic rejection without scanner output, got %v", err)
				}
				return
			}
			source, firstErr := os.ReadFile(trace)
			rendered, secondErr := os.ReadFile(trace + ".render")
			if err != nil || firstErr != nil || secondErr != nil || !out.MedicalHold || out.Engine != EngineName+"+clamav" ||
				!bytes.Equal(source, raw) || !bytes.Equal(rendered, out.CleanBytes) || bytes.Equal(source, rendered) {
				t.Fatalf("incomplete antivirus checks: %v %v %v", firstErr, secondErr, err)
			}
		})
	}
}
