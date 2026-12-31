package filescan

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"testing"

	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

func checkStillPhoto(t *testing.T, name string, raw []byte, wantName, mime string, width, height int) image.Image {
	t.Helper()
	res, err := ScanAndSanitize(t.Context(), raw, Options{Filename: name, CheckMedicalScan: true})
	if err != nil {
		t.Fatal(err)
	}
	img, format, err := image.Decode(bytes.NewReader(res.CleanBytes))
	if err != nil || "image/"+format != mime || !res.Sanitized || res.MIME != mime || res.SafeName != wantName || img.Bounds() != image.Rect(0, 0, width, height) {
		t.Fatalf("%s -> %s (%s), wanted %s %dx%d, decode err %v", name, res.SafeName, format, wantName, width, height, err)
	}
	if bytes.Contains(res.CleanBytes, []byte("Exif\x00\x00")) || bytes.Contains(res.CleanBytes, []byte("fixture-metadata")) {
		t.Fatal("camera metadata retained")
	}
	return img
}

func cameraJPEG(t *testing.T) []byte {
	jpg := makeCleanJPEG(t, 128, 80, "fixture-metadata")
	// Little-endian EXIF orientation 6, camera held vertically.
	app1 := []byte("\xff\xe1\x00\x22Exif\x00\x00II\x2a\x00\x08\x00\x00\x00\x01\x00\x12\x01\x03\x00\x01\x00\x00\x00\x06\x00\x00\x00\x00\x00\x00\x00")
	return bytes.Join([][]byte{jpg[:2], app1, jpg[2:]}, nil)
}

func TestCameraPhoto(t *testing.T) {
	jpg := cameraJPEG(t)
	t.Run("rotation", func(t *testing.T) {
		checkStillPhoto(t, "IMG_0001.JPG", jpg, "IMG_0001.JPG", "image/jpeg", 80, 128)
	})
	t.Run("transcoded by picker", func(t *testing.T) {
		checkStillPhoto(t, "IMG_0002.HEIC", jpg, "IMG_0002.jpg", "image/jpeg", 80, 128)
		checkStillPhoto(t, "image", jpg, "image.jpg", "image/jpeg", 80, 128)
	})
	frame := image.NewPaletted(image.Rect(0, 0, 32, 32), color.Palette{color.White, color.Black})
	var single, animated, bitmap bytes.Buffer
	if err := gif.Encode(&single, frame, nil); err != nil {
		t.Fatal(err)
	}
	if err := gif.EncodeAll(&animated, &gif.GIF{Image: []*image.Paletted{frame, frame}, Delay: []int{1, 1}}); err != nil {
		t.Fatal(err)
	}
	if err := bmp.Encode(&bitmap, frame); err != nil {
		t.Fatal(err)
	}
	t.Run("single frame GIF", func(t *testing.T) {
		checkStillPhoto(t, "photo.gif", single.Bytes(), "photo.png", "image/png", 32, 32)
	})
	t.Run("BMP", func(t *testing.T) {
		checkStillPhoto(t, "scan.bmp", bitmap.Bytes(), "scan.png", "image/png", 32, 32)
	})
	t.Run("WebP becomes previewable PNG", func(t *testing.T) {
		// cwebp -lossless of a synthetic blue rectangle.
		webp, err := base64.StdEncoding.DecodeString("UklGRiQAAABXRUJQVlA4TBcAAAAvf8ATAAfQm+h//8MAJIT/+6WI/qf+AAA=")
		if err != nil {
			t.Fatal(err)
		}
		checkStillPhoto(t, "scan.webp", webp, "scan.png", "image/png", 128, 80)
	})
	png := makeCleanPNG(t, 32, 32, "")
	for name, data := range map[string][]byte{
		"animated.gif":  animated.Bytes(),
		"animated.png":  bytes.Join([][]byte{png[:33], makePNGChunk("acTL", []byte{0, 0, 0, 2, 0, 0, 0, 0}), png[33:]}, nil),
		"mixed.gif":     append(bytes.Clone(single.Bytes()), []byte("<script>")...),
		"mixed.bmp":     append(bytes.Clone(bitmap.Bytes()), []byte("%PDF-")...),
		"wrong.pdf":     jpg,
		"wrong.svg":     jpg,
		"wrong.exe":     jpg,
		"HN-651187.jpg": jpg,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ScanAndSanitize(t.Context(), data, Options{Filename: name, CheckMedicalScan: true}); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
	t.Run("metadata stripping does not bypass medical gate", func(t *testing.T) {
		if _, err := ScanAndSanitize(t.Context(), makeMedicalScanPNG(t), Options{Filename: "scan.heic", CheckMedicalScan: true}); !errors.Is(err, ErrBlockedMedicalScan) {
			t.Fatalf("medical image: %v", err)
		}
	})
}

func TestPhotoOrientation(t *testing.T) {
	img := image.NewGray(image.Rect(0, 0, 3, 2))
	copy(img.Pix, "abcdef")
	for i, want := range []string{"abcdef", "cbafed", "fedcba", "defabc", "adbecf", "daebfc", "fcebda", "cfbead"} {
		got := orientPhoto(img, uint16(i+1))
		var pixels []byte
		for y := 0; y < got.Bounds().Dy(); y++ {
			for x := 0; x < got.Bounds().Dx(); x++ {
				r, _, _, _ := got.At(x, y).RGBA()
				pixels = append(pixels, byte(r>>8))
			}
		}
		if string(pixels) != want {
			t.Errorf("orientation %d: got %q, want %q", i+1, pixels, want)
		}
	}
}

func TestPhotoTIFF(t *testing.T) {
	var buf bytes.Buffer
	if err := tiff.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 20, 16)), &tiff.Options{Compression: tiff.Deflate}); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	t.Run("one page", func(t *testing.T) {
		checkStillPhoto(t, "ภาพ.tiff", raw, "ภาพ.png", "image/png", 20, 16)
	})
	order := binary.LittleEndian
	second := bytes.Clone(raw)
	ifd := order.Uint32(second[4:])
	next := ifd + 2 + 12*uint32(order.Uint16(second[ifd:]))
	order.PutUint32(second[next:], ifd)
	for name, data := range map[string][]byte{
		"two.tif":       second,
		"mixed.tiff":    append(bytes.Clone(raw), []byte("%PDF-")...),
		"truncated.tif": raw[:len(raw)-1],
		"invalid.tif":   []byte("II*\x00\xff\xff\xff\xff"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ScanAndSanitize(t.Context(), data, Options{Filename: name}); err == nil {
				t.Fatal("expected rejection")
			}
		})
	}
}
