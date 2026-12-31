package phiguard_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
)

// Class 6 (pixels): a medical image is held at any contrast and with a coloured stripe or frame over it.
// Rows are 256 px renders; each is screened plain, at half and a third of its contrast, and under a stripe.

func ctShade(x, y int) uint8 {
	dx, dy := x-128, y-128
	switch r2 := dx*dx + dy*dy; {
	case y < 12 && x < 120 && (x/3+y)%4 == 0:
		return 255
	case r2 < 30*30 && dx > 0:
		return 235
	case r2 < 100*100:
		return uint8(60 + r2*140/(100*100) + (x^y)&15)
	}
	return uint8(4 + (x*7+y*13)%6)
}

func dxShade(x, y int) uint8 { return uint8(40 + x*150/256 + (x*y)%12) }

func pageShade(x, y int) uint8 {
	if y%16 < 3 && x > 16 && x < 240 {
		return 20
	}
	return 250
}

// render draws shade through tone, with a coloured band of the given width across the middle (0: none).
func render(shade func(x, y int) uint8, tone func(uint8) uint8, stripe int, vertical bool) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			g := tone(shade(x, y))
			c := color.RGBA{g, g, g, 255}
			if p := x; stripe > 0 {
				if !vertical {
					p = y
				}
				if p >= 128-stripe/2 && p < 128+stripe-stripe/2 {
					c = color.RGBA{200, 40, 40, 255}
				}
			}
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return buf.Bytes()
}

func TestShadedCameraSurfaces(t *testing.T) {
	for name, shade := range map[string]func(x, y int) uint8{
		"paper":        func(x, y int) uint8 { return uint8(155 + 90*x/256) },
		"tilted paper": func(x, y int) uint8 { return uint8(149 + (76*y+16*x)/256) },
		"box": func(x, y int) uint8 {
			if x > 64 && x < 192 && y > 85 && y < 171 {
				return uint8(70 + 45*y/256)
			}
			return uint8(137 + 100*x/256)
		},
	} {
		if phiguard.LooksMedicalScan(render(shade, func(g uint8) uint8 { return g }, 0, false)) {
			t.Errorf("%s held", name)
		}
	}
}

func TestBrightMedicalPixels(t *testing.T) {
	for name, shade := range map[string]func(x, y int) uint8{"CT": ctShade, "DX": dxShade} {
		for exposure, tone := range map[string]func(uint8) uint8{
			"light":    func(g uint8) uint8 { return uint8(min(255, int(g)+75)) },
			"washed":   func(g uint8) uint8 { return 142 + g/2 },
			"negative": func(g uint8) uint8 { return 255 - g },
		} {
			for _, stripe := range []int{0, 16} {
				if !phiguard.LooksMedicalScan(render(shade, tone, stripe, true)) {
					t.Errorf("%s %s (stripe %d) released", name, exposure, stripe)
				}
			}
		}
	}
}

func TestAmbiguousShadowsStayHeld(t *testing.T) {
	for name, shade := range map[string]func(x, y int) uint8{
		"noisy ramp":               func(x, y int) uint8 { return uint8(149 + 76*y/256 + 16*x/256 + (31*x+37*y+x*y)%7 - 3) },
		"brightened film gradient": func(x, y int) uint8 { return uint8(130 + (20+(x+y)*170/512)*3/5) },
		"small scan on a light page": func(x, y int) uint8 {
			if x >= 112 && x < 144 && y >= 112 && y < 144 {
				return ctShade(8*(x-112), 8*(y-112))
			}
			return uint8(155 + 90*x/256)
		},
		"scan on a light page": func(x, y int) uint8 {
			if x >= 64 && x < 192 && y >= 64 && y < 192 {
				return ctShade(2*(x-64), 2*(y-64))
			}
			return uint8(155 + 90*x/256)
		},
	} {
		if !phiguard.LooksMedicalScan(render(shade, func(g uint8) uint8 { return g }, 0, false)) {
			t.Errorf("%s released", name)
		}
	}
}

func TestR2MedicalPixels(t *testing.T) {
	tones := map[string]func(uint8) uint8{
		"full":        func(g uint8) uint8 { return g },
		"half to mid": func(g uint8) uint8 { return 64 + g/2 },
		"half dark":   func(g uint8) uint8 { return g / 2 },
		"third dark":  func(g uint8) uint8 { return g / 3 },
	}
	stripes := []struct {
		name     string
		width    int
		vertical bool
	}{{"", 0, false}, {" vertical 8px stripe", 8, true}, {" horizontal 8px stripe", 8, false}, {" vertical 16px stripe", 16, true}}
	for name, shade := range map[string]func(x, y int) uint8{"CT": ctShade, "DX": dxShade} {
		for tn, tone := range tones {
			for _, s := range stripes {
				if !phiguard.LooksMedicalScan(render(shade, tone, s.width, s.vertical)) {
					t.Errorf("%s %s%s passed", name, tn, s.name)
				}
			}
		}
	}
	// Paper passes at full and half contrast, with or without a stripe; a colour photo passes.
	for tn, tone := range map[string]func(uint8) uint8{"full": tones["full"], "half to mid": tones["half to mid"]} {
		for _, s := range stripes {
			if phiguard.LooksMedicalScan(render(pageShade, tone, s.width, s.vertical)) {
				t.Errorf("scanned page %s%s held", tn, s.name)
			}
		}
	}
	photo := image.NewRGBA(image.Rect(0, 0, 256, 256))
	for y := range 256 {
		for x := range 256 {
			photo.Set(x, y, color.RGBA{uint8(x), uint8(y), uint8(255 - x), 255})
		}
	}
	var buf bytes.Buffer
	_ = png.Encode(&buf, photo)
	if phiguard.LooksMedicalScan(buf.Bytes()) {
		t.Error("colour photo held")
	}
}
