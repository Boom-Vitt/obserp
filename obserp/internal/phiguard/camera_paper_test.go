package phiguard_test

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"testing"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

func TestCameraPaperInUnevenLight(t *testing.T) {
	const w, h = 1152, 1536
	for _, tc := range []struct{ name, kind string }{
		{"dim", "document"}, {"table", "document"}, {"blue", "document"}, {"dim inset", ""}, {"table inset", ""},
		{"receipt", "document"}, {"paper", "blank"}, {"faint inset", ""}, {"film", ""}, {"smudge", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			small := image.NewGray(image.Rect(0, 0, w/4, h/4))
			pen := font.Drawer{Dst: small, Src: image.White, Face: basicfont.Face7x13}
			if tc.name != "paper" {
				for i, line := range []string{"Office supply store", "Receipt   No. 07030", "Date      2026-12-21", "Line A                100.00", "Line B                 35.50", "Total                 135.50"} {
					pen.Dot = fixed.P(18, 35+29*i)
					pen.DrawString(line)
				}
			}
			sheet := image.NewGray(image.Rect(0, 0, w, h))
			for y := range h {
				for x := range w {
					v := 149 + 85*x/w + 11*y/h + ((x*173 + y*941 + x*y*7) % 11) - 5
					if tc.name == "dim" || tc.name == "dim inset" {
						v -= 46
					}
					if small.GrayAt(x/4, y/4).Y > 0 {
						v = 29 + 14*(x%4+y%4)
					}
					if a, b := x-w/2, y-2*h/3; a >= 0 && a < 144 && b >= 0 && b < 144 {
						switch tc.name {
						case "faint inset", "dim inset", "table inset":
							v = 148 + int(dxShade(a*256/144, b*256/144))/2
						case "film":
							v = int(ctShade(a*256/144, b*256/144))
						case "smudge":
							v -= 26
						}
					}
					sheet.Pix[y*sheet.Stride+x] = byte(v)
				}
			}
			var frame image.Image = sheet
			if tc.name == "table" || tc.name == "table inset" || tc.name == "blue" {
				scene := image.NewRGBA(sheet.Bounds())
				surface := color.RGBA{128, 88, 65, 255}
				if tc.name == "blue" {
					surface.R, surface.B = surface.B, surface.R
				}
				draw.Draw(scene, scene.Bounds(), image.NewUniform(surface), image.Point{}, draw.Src)
				page := sheet.Bounds().Inset(w / 12)
				draw.Draw(scene, page, sheet, image.Point{}, draw.Src)
				frame = scene
			}
			for _, q := range []int{91, 90} {
				var buf bytes.Buffer
				if err := jpeg.Encode(&buf, frame, &jpeg.Options{Quality: q}); err != nil {
					t.Fatal(err)
				}
				var err error
				frame, err = jpeg.Decode(&buf)
				if err != nil {
					t.Fatal(err)
				}
				if tc.kind == "document" && !phiguard.LooksMedicalImage(frame) {
					t.Fatal("expected to require corroboration")
				}
				if tc.kind != "" {
					if !phiguard.OrdinaryPhotoSurface(frame, tc.kind) {
						t.Errorf("ordinary %s still held, JPEG %d", tc.kind, q)
					}
				} else {
					for _, kind := range []string{"blank", "document", "object"} {
						if phiguard.OrdinaryPhotoSurface(frame, kind) {
							t.Errorf("inset accepted as %s at %d", kind, q)
						}
					}
				}
			}
		})
	}
}
