package filescan

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"

	"github.com/Boom-Vitt/obserp/internal/phiguard"
	"github.com/Boom-Vitt/obserp/internal/raster"
	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	_ "golang.org/x/image/tiff"
	_ "golang.org/x/image/webp"
)

const (
	maxImageDimension       = 16384
	maxImagePixels    int64 = 64_000_000
	jpegQuality             = 90
	photoMaxEdge            = 4096
	ocrMaxEdge              = 1800
)

func isJPEGMagic(b []byte) bool {
	return len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF
}

func isPNGMagic(b []byte) bool {
	return len(b) >= 8 && bytes.Equal(b[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1A, '\n'})
}

func isWebPMagic(b []byte) bool {
	return len(b) >= 12 && bytes.Equal(b[:4], []byte("RIFF")) && bytes.Equal(b[8:12], []byte("WEBP"))
}

func sniffImageMagic(b []byte) string {
	switch {
	case isJPEGMagic(b):
		return "image/jpeg"
	case isPNGMagic(b):
		return "image/png"
	case isWebPMagic(b):
		return "image/webp"
	case bytes.HasPrefix(b, []byte("GIF87a")), bytes.HasPrefix(b, []byte("GIF89a")):
		return "image/gif"
	case len(b) >= 18 && string(b[:2]) == "BM" && b[6] == 0 && b[7] == 0:
		return "image/bmp"
	case bytes.HasPrefix(b, []byte("II*\x00")), bytes.HasPrefix(b, []byte("MM\x00*")):
		return "image/tiff"
	case len(b) >= 12 && string(b[4:8]) == "ftyp":
		switch string(b[8:12]) {
		case "heic", "heix", "heif", "mif1", "avif":
			return "image/heif"
		}
		return ""
	default:
		return ""
	}
}

// Only still HEIF/AVIF, with each top-level box fully accounted for. In
// particular, no movie tracks, appended bytes or open-ended media boxes.
func stillHEIF(b []byte) bool {
	meta, media := false, false
	for i := 0; i < len(b); {
		if len(b)-i < 8 {
			return false
		}
		n := uint64(binary.BigEndian.Uint32(b[i:]))
		if n == 1 && len(b)-i >= 16 && string(b[i+4:i+8]) == "mdat" {
			n = binary.BigEndian.Uint64(b[i+8:])
			if n < 16 {
				return false
			}
		}
		if n < 8 || n > uint64(len(b)-i) {
			return false
		}
		end := i + int(n)
		switch string(b[i+4 : i+8]) {
		case "ftyp":
			if i != 0 || n < 16 || n%4 != 0 {
				return false
			}
			for j := i + 16; j < end; j += 4 {
				switch string(b[j : j+4]) {
				case "avis", "msf1", "hevc", "hevx":
					return false
				}
			}
		case "meta":
			if meta {
				return false
			}
			meta = true
		case "mdat":
			if media {
				return false
			}
			media = true
		case "free":
			if len(bytes.Trim(b[i+8:end], "\x00")) != 0 {
				return false
			}
		default:
			return false
		}
		i = end
	}
	return meta && media
}

// Limit simultaneous pixel allocations even when a picker submits a whole album.
var photoSlots = make(chan struct{}, 1)

// Keep only the evidence from the source, not camera pixels or metadata.
type PhotoHold struct{ held, blank, object, document bool }

func (h PhotoHold) Allows(kind string) bool {
	return !h.held || kind == "blank" && h.blank || kind == "object" && h.object || kind == "document" && h.document
}

func scanAndSanitizeImage(ctx context.Context, raw []byte, mime string, opts Options, source *PhotoHold) ([]byte, string, bool, error) {
	select {
	case photoSlots <- struct{}{}:
		defer func() { <-photoSlots }()
	case <-ctx.Done():
		return nil, "", false, ctx.Err()
	}

	var img image.Image
	var err error
	orientation := uint16(1)
	if mime == "image/heif" {
		if !stillHEIF(raw) {
			return nil, "", false, ErrUnsupportedImage
		}
		img, err = decodeHEIF(ctx, raw)
	} else {
		img, err = decodeStill(raw, mime, &orientation)
	}
	if err != nil {
		return nil, "", false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, "", false, err
	}
	hold := opts.CheckMedicalScan && phiguard.LooksMedicalImage(img)
	if hold && !opts.LocalReview {
		return nil, "", false, ErrBlockedMedicalScan
	}
	if hold {
		*source = PhotoHold{held: true,
			blank:    phiguard.OrdinaryPhotoSurface(img, "blank"),
			object:   phiguard.OrdinaryPhotoSurface(img, "object"),
			document: phiguard.OrdinaryPhotoSurface(img, "document"),
		}
	}
	// Review shaded document candidates at the same scale in chat and OCR.
	// Keep the source hold above even if the resize removes detail.
	ocrSize := opts.PrepareImage || hold && source.document
	limit := photoMaxEdge
	if ocrSize {
		limit = ocrMaxEdge
	}
	b := img.Bounds()
	if edge := max(b.Dx(), b.Dy()); edge > limit {
		// Keep scratch memory bounded. BiLinear uses 32 bytes per source row × destination column.
		dst := image.NewRGBA(image.Rect(0, 0, max(1, b.Dx()*limit/edge), max(1, b.Dy()*limit/edge)))
		draw.ApproxBiLinear.Scale(dst, dst.Bounds(), img, b, draw.Src, nil)
		img = dst
	}
	img = orientPhoto(img, orientation)
	if hold && source.document {
		img = liftPaperShadows(img)
	}
	var out bytes.Buffer
	if mime == "image/jpeg" || mime == "image/heif" {
		mime = "image/jpeg"
		err = jpeg.Encode(&out, img, &jpeg.Options{Quality: jpegQuality})
	} else {
		mime = "image/png"
		err = png.Encode(&out, img)
	}
	if err != nil {
		return nil, "", false, ErrUnsupportedImage
	}
	maxOutput := int(DefaultMaxBytes)
	if ocrSize {
		maxOutput = raster.MaxBytes
	}
	if out.Len() > maxOutput {
		// Composite transparency on paper before lossy conversion.
		page := image.NewRGBA(img.Bounds())
		draw.Draw(page, page.Bounds(), image.White, image.Point{}, draw.Src)
		draw.Draw(page, page.Bounds(), img, image.Point{}, draw.Over)
		out.Reset()
		mime = "image/jpeg"
		if err := jpeg.Encode(&out, page, &jpeg.Options{Quality: 80}); err != nil || out.Len() > maxOutput {
			return nil, "", false, ErrTooLarge
		}
	}
	if opts.CheckMedicalScan && phiguard.LooksMedicalScan(out.Bytes()) {
		hold = true
	}
	if hold && !opts.LocalReview {
		return nil, "", false, ErrBlockedMedicalScan
	}
	return out.Bytes(), mime, hold, nil
}

// Lift dim midtones only after source verification. Keep the whole frame for review.
func liftPaperShadows(img image.Image) image.Image {
	b := img.Bounds()
	pale := 0
	for y := range 16 {
		for x := range 16 {
			r, g, blue, _ := img.At(b.Min.X+(2*x+1)*b.Dx()/32, b.Min.Y+(2*y+1)*b.Dy()/32).RGBA()
			if min(r, g, blue) >= 215*257 {
				pale++
			}
		}
	}
	if pale*10 >= 16*16 {
		return img
	}
	out := image.NewNRGBA(b)
	draw.Draw(out, b, img, b.Min, draw.Src)
	for i, c := range out.Pix {
		if i%4 != 3 {
			v := int(c)
			out.Pix[i] = byte(v + min(40, max(0, v-40), (255-v)*4/5))
		}
	}
	return out
}

func decodeStill(raw []byte, mime string, orientation *uint16) (image.Image, error) {
	if mime == "image/tiff" && !singleTIFF(raw) {
		return nil, ErrUnsupportedImage
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrUnsupportedImage
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxImageDimension || cfg.Height > maxImageDimension ||
		int64(cfg.Width)*int64(cfg.Height) > maxImagePixels {
		return nil, ErrBlockedImageBomb
	}

	var end int
	var ok bool
	switch mime {
	case "image/jpeg":
		end, ok = findJPEGEnd(raw, orientation)
	case "image/png":
		end, ok = findPNGEnd(raw, orientation)
	case "image/webp":
		end, ok = findWebPEnd(raw, orientation)
	case "image/tiff":
		end, ok, *orientation = len(raw), true, exifOrientation(raw)
	case "image/gif", "image/bmp":
		// GIF Decode stops after one frame. Require the trailer immediately
		// afterwards so animations never allocate or silently lose more frames.
		r := bytes.NewReader(raw)
		decode := bmp.Decode
		if mime == "image/gif" {
			decode = gif.Decode
		}
		img, err := decode(r)
		if err != nil || img.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
			return nil, ErrUnsupportedImage
		}
		if mime == "image/gif" {
			if next, err := r.ReadByte(); err != nil || next != 0x3b {
				return nil, ErrUnsupportedImage
			}
		}
		if r.Len() != 0 {
			return nil, ErrBlockedPolyglot
		}
		return img, nil
	}
	if !ok {
		return nil, ErrUnsupportedImage
	}
	trailing := raw[end:]
	if reason, hit := detectTrailingPolyglot(trailing); hit {
		return nil, fmt.Errorf("%w: %s appended to %s", ErrBlockedPolyglot, reason, mime)
	}
	if sniffImageMagic(bytes.TrimLeft(trailing, "\x00 \t\r\n")) != "" {
		return nil, ErrUnsupportedImage
	}
	img, _, err := image.Decode(bytes.NewReader(raw[:end]))
	if err != nil || img.Bounds() != image.Rect(0, 0, cfg.Width, cfg.Height) {
		return nil, ErrUnsupportedImage
	}
	return img, nil
}

func findWebPEnd(b []byte, orientation *uint16) (int, bool) {
	end := int64(binary.LittleEndian.Uint32(b[4:8])) + 8
	if end > int64(len(b)) {
		return 0, false
	}
	frames := 0
	for i := int64(12); i < end; {
		if end-i < 8 {
			return 0, false
		}
		n := int64(binary.LittleEndian.Uint32(b[i+4:]))
		next := i + 8 + n
		if next > end {
			return 0, false
		}
		switch string(b[i : i+4]) {
		case "ANIM", "ANMF":
			return 0, false
		case "VP8X":
			if n != 10 || b[i+8]&2 != 0 {
				return 0, false
			}
		case "VP8 ", "VP8L":
			frames++
		case "EXIF":
			*orientation = exifOrientation(b[i+8 : next])
		}
		i = next + n%2
	}
	return int(end), frames == 1
}

// findJPEGEnd walks JPEG segments from SOI (FF D8) to the true image EOI (FF D9),
// avoiding false hits on embedded EXIF thumbnails and trailing-payload FF D9 bytes.
func findJPEGEnd(b []byte, orientation *uint16) (int, bool) {
	if len(b) < 4 || b[0] != 0xFF || b[1] != 0xD8 {
		return 0, false
	}
	i := 2
	for i < len(b) {
		// Find marker prefix 0xFF.
		if b[i] != 0xFF {
			return 0, false
		}
		for i < len(b) && b[i] == 0xFF {
			i++
		}
		if i >= len(b) {
			return 0, false
		}
		marker := b[i]
		i++

		if marker == 0xD9 { // EOI
			return i, true
		}
		if marker == 0x00 || marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if i+2 > len(b) {
			return 0, false
		}
		segLen := int(binary.BigEndian.Uint16(b[i : i+2]))
		if segLen < 2 || i+segLen > len(b) {
			return 0, false
		}
		if marker == 0xe1 && bytes.HasPrefix(b[i+2:i+segLen], []byte("Exif\x00\x00")) {
			*orientation = exifOrientation(b[i+2 : i+segLen])
		}
		i += segLen

		if marker == 0xDA { // SOS: scan entropy-coded data until next real marker.
			for i < len(b) {
				if b[i] != 0xFF {
					i++
					continue
				}
				j := i + 1
				for j < len(b) && b[j] == 0xFF {
					j++
				}
				if j >= len(b) {
					return 0, false
				}
				next := b[j]
				if next == 0x00 || (next >= 0xD0 && next <= 0xD7) {
					i = j + 1
					continue
				}
				// Reached next marker (e.g. EOI 0xD9 or progressive scan DHT/SOS).
				i = j - 1
				break
			}
		}
	}
	return 0, false
}

// findPNGEnd walks PNG chunks to the end of IEND (+ 4-byte CRC).
func findPNGEnd(b []byte, orientation *uint16) (int, bool) {
	if !isPNGMagic(b) {
		return 0, false
	}
	i := 8
	for i+12 <= len(b) {
		chunkLen := int64(binary.BigEndian.Uint32(b[i : i+4]))
		chunkType := b[i+4 : i+8]
		next := int64(i) + 12 + chunkLen
		if chunkLen < 0 || next > int64(len(b)) {
			return 0, false
		}
		switch string(chunkType) {
		case "acTL", "fcTL", "fdAT":
			return 0, false
		case "eXIf":
			*orientation = exifOrientation(b[i+8 : next-4])
		case "IEND":
			return int(next), chunkLen == 0
		}
		i = int(next)
	}
	return 0, false
}

// detectTrailingPolyglot inspects bytes appended after an image/PDF end marker for
// executable magic, archives, embedded PDFs, or active script payloads.
func detectTrailingPolyglot(trailing []byte) (string, bool) {
	trimmed := bytes.TrimLeft(trailing, "\x00 \t\r\n")
	if len(trimmed) == 0 {
		return "", false
	}
	if reason, blocked := detectExecutableHeader(trimmed); blocked {
		return reason, true
	}
	if isZIPMagic(trimmed) || bytes.Contains(trimmed, []byte{'P', 'K', 0x03, 0x04}) {
		return "ZIP/archive payload", true
	}
	if bytes.Contains(trimmed, []byte{0x7f, 'E', 'L', 'F'}) {
		return "ELF binary payload", true
	}
	if bytes.Contains(trimmed, []byte{0xFE, 0xED, 0xFA, 0xCE}) ||
		bytes.Contains(trimmed, []byte{0xFE, 0xED, 0xFA, 0xCF}) ||
		bytes.Contains(trimmed, []byte{0xCE, 0xFA, 0xED, 0xFE}) ||
		bytes.Contains(trimmed, []byte{0xCF, 0xFA, 0xED, 0xFE}) {
		return "Mach-O binary payload", true
	}
	if bytes.Contains(trimmed, []byte{'P', 'E', 0x00, 0x00}) && bytes.Contains(trimmed, []byte{'M', 'Z'}) {
		return "PE executable payload", true
	}
	if bytes.Contains(trimmed, []byte("%PDF-")) {
		return "embedded PDF payload", true
	}
	if bytes.Contains(trimmed, []byte("#!/")) {
		return "shebang script payload", true
	}
	if rePHPHeader.Match(trimmed) {
		return "PHP script payload", true
	}
	if reScriptTag.Match(trimmed) || reHTMLTagHandler.Match(trimmed) {
		return "HTML/JS script payload", true
	}
	return "", false
}
