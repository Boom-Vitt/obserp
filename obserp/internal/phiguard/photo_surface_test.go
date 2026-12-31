package phiguard_test

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"math/rand"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Synthetic fixtures only. A washed-out film can get the same high-confidence
// verdict as a blank page, so exercise all three verdicts on each control.
func TestOrdinaryPhotoSurface(t *testing.T) {
	const w, h = 960, 720
	for _, subject := range []string{"paper", "box", "shadedBox", "receipt", "dx", "ct", "ctInset", "unknown"} {
		t.Run(subject, func(t *testing.T) {
			m := image.NewGray(image.Rect(0, 0, w, h))
			rng := rand.New(rand.NewSource(963))
			for y := range h {
				for x := range w {
					a, b := x*256/w, y*256/h
					value := 155 + 90*x/w + rng.Intn(7) - 3
					switch subject {
					case "box", "shadedBox":
						if subject == "shadedBox" {
							value = 137 + 100*x/w
						}
						if x > w/4 && x < 3*w/4 && y > h/3 && y < 2*h/3 {
							value = 70 + 45*y/h
						}
					case "receipt":
						value = 250
						if x > 160 && x < 610 && y > 120 && y < 490 && y%54 < 8 {
							value = 12
						}
					case "dx":
						value = 142 + int(dxShade(a, b))/2
					case "ct":
						value = 142 + int(ctShade(a, b))/2
					case "ctInset":
						if a >= 112 && a < 144 && b >= 112 && b < 144 {
							value = int(ctShade((a-112)*8, (b-112)*8))
						}
					case "unknown":
						value = 140 + 96*x/w + (x*y)%5
					}
					m.Pix[y*m.Stride+x] = uint8(value)
				}
			}
			var buf bytes.Buffer
			if err := jpeg.Encode(&buf, m, &jpeg.Options{Quality: 94}); err != nil {
				t.Fatal(err)
			}
			decoded, err := jpeg.Decode(&buf)
			if err != nil {
				t.Fatal(err)
			}
			for _, img := range []image.Image{m, decoded} {
				switch subject {
				case "paper", "box", "shadedBox", "receipt":
					kind := map[string]string{"paper": "blank", "box": "object", "shadedBox": "object", "receipt": "document"}[subject]
					if !phiguard.OrdinaryPhotoSurface(img, kind) {
						t.Errorf("missing evidence for %s", kind)
					}
				default:
					for _, kind := range []string{"blank", "object", "document", "other"} {
						if phiguard.OrdinaryPhotoSurface(img, kind) {
							t.Errorf("unsafe pixels accepted as %s", kind)
						}
					}
				}
			}
		})
	}
}

// The CT occupies too little area to fill six bands in the page histogram.
func TestSmallScanOnShadedPaper(t *testing.T) {
	const w, h = 1280, 960
	sheet := image.NewGray(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := 155 + 90*x/w + (x*73+y*97+x*y)%3 - 1
			a, b := x*256/w-108, y*256/h-108
			if a >= 0 && b >= 0 && a < 40 && b < 40 {
				v = int(ctShade(128+(a-20)*128/20, 128+(b-20)*128/20))
			}
			sheet.Pix[y*sheet.Stride+x] = uint8(v)
		}
	}
	var raw bytes.Buffer
	if err := jpeg.Encode(&raw, sheet, &jpeg.Options{Quality: 94}); err != nil {
		t.Fatal(err)
	}
	img, err := jpeg.Decode(&raw)
	if err != nil {
		t.Fatal(err)
	}
	for _, frame := range []image.Image{sheet, img} {
		if !phiguard.LooksMedicalImage(frame) {
			t.Error("missed a small CT on shaded paper")
		}
		for _, kind := range []string{"blank", "object", "document"} {
			if phiguard.OrdinaryPhotoSurface(frame, kind) {
				t.Errorf("CT allowed as %s", kind)
			}
		}
	}
}

func TestCameraReviewBeforeAndAfterJPEG(t *testing.T) {
	const w, h = 960, 720
	for _, tc := range []struct{ name, kind string }{
		{"washed DX", ""}, {"viewer border", ""}, {"inset DX", ""}, {"shaded receipt", "document"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := image.NewGray(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					v := 118 + 67*(40+(x*256/w)*150/256+(x*y)%12)/100
					switch tc.name {
					case "viewer border":
						if x < w/24 || x > w-w/24 || y < h/24 || y > h-h/24 {
							v = 10
						}
					case "inset DX", "shaded receipt":
						v = 149 + 76*x/w + 16*y/h + (x*y+31*x+37*y)%7 - 3
						if tc.name == "shaded receipt" {
							if y%60 < 9 && x > w/5 && x < 4*w/5 && (x/14)%6 != 0 {
								v = 55
							}
						} else if a, b := x-w/2+105, y-h/2+105; a >= 0 && a < 210 && b >= 0 && b < 210 {
							v = 64 + int(dxShade(a*256/211, b*256/211))/2
						}
					}
					page.Pix[y*page.Stride+x] = uint8(v)
				}
			}
			var frame image.Image = page
			for _, quality := range []int{94, 90} {
				var buf bytes.Buffer
				if err := jpeg.Encode(&buf, frame, &jpeg.Options{Quality: quality}); err != nil {
					t.Fatal(err)
				}
				var err error
				frame, err = jpeg.Decode(&buf)
				if err != nil {
					t.Fatal(err)
				}
				if !phiguard.LooksMedicalImage(frame) {
					t.Errorf("missing review signal at %d", quality)
				}
				for _, kind := range []string{"blank", "document", "object"} {
					if got := phiguard.OrdinaryPhotoSurface(frame, kind); got != (kind == tc.kind) {
						t.Errorf("quality %d as %s = %t", quality, kind, got)
					}
				}
			}
		})
	}
}

func TestSmoothShadowAcrossPaper(t *testing.T) {
	const w, h = 960, 720
	sheet := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			v := uint8(140 + 96*x/w)
			sheet.SetRGBA(x, y, color.RGBA{v, v - 1, v - 3, 255})
		}
	}
	var frame image.Image = sheet
	for pass := range 2 {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, frame, &jpeg.Options{Quality: 90}); err != nil {
			t.Fatal(err)
		}
		var err error
		frame, err = jpeg.Decode(&buf)
		if err != nil {
			t.Fatal(err)
		}
		if !phiguard.OrdinaryPhotoSurface(frame, "blank") {
			t.Errorf("smooth shaded paper rejected on JPEG pass %d", pass+1)
		}
	}
}
