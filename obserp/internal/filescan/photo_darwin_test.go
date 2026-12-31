//go:build darwin && cgo && !ios

package filescan

import (
	"bytes"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func cameraHEIC(t *testing.T, input []byte) []byte {
	t.Helper()
	dir := t.TempDir()
	in, out := filepath.Join(dir, "in.jpg"), filepath.Join(dir, "out.heic")
	if err := os.WriteFile(in, input, 0600); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.CommandContext(t.Context(), "/usr/bin/sips", "-s", "format", "heic", in, "--out", out).CombinedOutput(); err != nil {
		t.Fatalf("sips fixture: %v %s", err, output)
	}
	heic, err := os.ReadFile(out)
	if err != nil || len(heic) < 12 || !bytes.Equal(heic[4:8], []byte("ftyp")) {
		t.Fatalf("expected real HEIC: %v", err)
	}
	return heic
}

func TestLocalReviewHEIC(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	for _, tc := range []struct {
		name   string
		source []byte
		hold   bool
	}{
		{"bright", cameraJPEG(t), false},
		{"film", makeMedicalScanPNG(t), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := cameraHEIC(t, tc.source)
			opts := Options{Filename: "photo.HEIC", CheckMedicalScan: true, LocalReview: true}
			out, err := ScanAndSanitize(t.Context(), raw, opts)
			if err != nil || out.MedicalHold != tc.hold || !out.Sanitized || out.MIME != "image/jpeg" || out.SafeName != "photo.jpg" {
				t.Fatalf("expected rendered JPEG with hold=%t, err=%v", tc.hold, err)
			}
			if tc.hold {
				opts.LocalReview = false
				if r, err := ScanAndSanitize(t.Context(), raw, opts); r != nil || !errors.Is(err, ErrBlockedMedicalScan) {
					t.Fatal("ordinary HEIC hold lost")
				}
			}
		})
	}
}

func TestShadedReceiptHEIC(t *testing.T) {
	checkShadedPaper(t, 48, cameraHEIC)
}

func TestCameraHEIC(t *testing.T) {
	heic := cameraHEIC(t, cameraJPEG(t))
	t.Run("iPhone portrait", func(t *testing.T) {
		checkStillPhoto(t, "IMG_0003.HEIC", heic, "IMG_0003.jpg", "image/jpeg", 80, 128)
		checkStillPhoto(t, "IMG_0004.heif", heic, "IMG_0004.jpg", "image/jpeg", 80, 128)
	})
	for name, raw := range map[string][]byte{
		"truncated.heic": heic[:len(heic)/2],
		"mixed.heic":     append(bytes.Clone(heic), []byte("<script>")...),
		"sequence.heic":  append(bytes.Clone(heic), heic...),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ScanAndSanitize(t.Context(), raw, Options{Filename: name}); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}

func TestCameraAVIF(t *testing.T) {
	// A single synthetic 80x64 turquoise frame, encoded with libsvtav1.
	raw, err := base64.StdEncoding.DecodeString("AAAAIGZ0eXBhdmlmAAAAAGF2aWZtaWYxbWlhZk1BMUIAAAD5bWV0YQAAAAAAAAAvaGRscgAAAAAAAAAAcGljdAAAAAAAAAAAAAAAAFBpY3R1cmVIYW5kbGVyAAAAAA5waXRtAAAAAAABAAAAHmlsb2MAAAAARAAAAQABAAAAAQAAASEAAAAlAAAAKGlpbmYAAAAAAAEAAAAaaW5mZQIAAAAAAQAAYXYwMUNvbG9yAAAAAGppcHJwAAAAS2lwY28AAAAUaXNwZQAAAAAAAABQAAAAQAAAABBwaXhpAAAAAAMICAgAAAAMYXYxQ4EADAAAAAATY29scm5jbHgAAgACAAIAAAAAF2lwbWEAAAAAAAAAAQABBAECgwQAAAAtbWRhdAoLAgAABRln/iV8gCAyFhAAlgECihBAgAAAAyVLDoxoQtVqvjg=")
	if err != nil {
		t.Fatal(err)
	}
	img := checkStillPhoto(t, "frame.avif", raw, "frame.jpg", "image/jpeg", 80, 64)
	r, g, b, _ := img.At(40, 32).RGBA()
	if r>>8 > 50 || g>>8 < 120 || b>>8 < 120 {
		t.Fatalf("expected turquoise pixels, got RGB(%d, %d, %d)", r>>8, g>>8, b>>8)
	}
}
